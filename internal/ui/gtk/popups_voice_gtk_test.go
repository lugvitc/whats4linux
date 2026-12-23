// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// The recording bar showed "Default microph…" with 72 px of empty bar
// beside it: the source name was capped at 13 characters. The name uses
// the room the bar has and is cut only when the bar is too narrow.
func TestRecordingSourceNameUsesRoom(t *testing.T) {
	bad := &popProblems{}
	defer bad.report(t)
	var bar *gtk.Box
	var frame *gtk.ScrolledWindow
	// shown waits for the bar at width and then reports whether the name
	// is cut short.
	shown := func(name string, width int, wantCut bool) []uiStep {
		return []uiStep{
			{name + ": width", func(u *ui) bool { frame.SetSizeRequest(width, -1); return true }},
			{name + ": laid out", func(u *ui) bool {
				l := u.chatView.input.micPickerLabel
				if !l.Mapped() || bar.Width() != width || l.Width() == 0 {
					return false
				}
				_, natural, _, _ := l.Measure(gtk.OrientationHorizontal, -1)
				cut := l.Layout().IsEllipsized()
				if cut != wantCut {
					bad.addf("%s: name %q cut=%v in a %d px bar (label %d px, needs %d), want cut=%v",
						name, l.Text(), cut, width, l.Width(), natural, wantCut)
				}
				return true
			}},
		}
	}
	// The light theme: the bar and its menu are dark in both themes.
	runUISteps(t, newM5(t), Options{Theme: "light"}, steps(
		stepLoaded,
		stepOpenSlow(fake.M5GroupID),
		uiStep{"a recording bar", func(u *ui) bool {
			// The source button, room to spare and one more control, as
			// startRecording lays them out.
			spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
			spacer.SetHExpand(true)
			other := gtk.NewBox(gtk.OrientationHorizontal, 0)
			other.SetSizeRequest(40, 40)
			bar = gtk.NewBox(gtk.OrientationHorizontal, 4)
			bar.AddCSSClass("voice-recording-bar")
			bar.Append(u.chatView.input.micPicker)
			bar.Append(spacer)
			bar.Append(other)
			// A frame that gives the bar the width asked for, whatever
			// the bar would like.
			frame = gtk.NewScrolledWindow()
			frame.SetPolicy(gtk.PolicyExternal, gtk.PolicyNever)
			frame.SetChild(bar)
			frame.SetHAlign(gtk.AlignCenter)
			frame.SetVAlign(gtk.AlignCenter)
			u.surface.AddOverlay(frame)
			return true
		}},
		shown("default name, room to spare", 400, false),
		uiStep{"a long device name", func(u *ui) bool {
			u.chatView.input.micPickerLabel.SetText("HDA Intel PCH, ALC897 Analog (front microphone)")
			return true
		}},
		shown("long name, room to spare", 600, false),
		shown("long name, narrow bar", 180, true),
		uiStep{"default name again", func(u *ui) bool {
			u.chatView.input.micPickerLabel.SetText("Default microphone")
			frame.SetSizeRequest(400, -1)
			return true
		}},
		// The source menu keeps its dark sheet in the light theme.
		popProbe(t, "light-recording-source", func(u *ui) *gtk.Popover {
			u.chatView.input.micPicker.Popup()
			return u.chatView.input.micPicker.Popover()
		}, func(u *ui, p *gtk.Popover) {
			f, err := readPopFrame(p, t.TempDir())
			if err != nil {
				bad.addf("recording source menu: %v", err)
				return
			}
			if sheet := popHex("#242525"); !popNear(f.bg, sheet, 3) {
				bad.addf("recording source menu painted %v in the light theme, want its dark sheet %v", f.bg, sheet)
			}
		}),
		uiStep{"bar removed", func(u *ui) bool {
			bar.Remove(u.chatView.input.micPicker)
			u.surface.RemoveOverlay(frame)
			return true
		}},
	)...)
}
