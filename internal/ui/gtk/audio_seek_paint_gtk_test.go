//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// audioSeekProbe copies the stock scale rules that paint the trough's
// frame and the knob's body and frame.
const audioSeekProbe = `
scale > trough { border: 1px solid ` + themeLeakColor + `; }
scale > trough > highlight { border: 1px solid ` + themeLeakColor + `; }
scale > trough > slider { border: 1px solid ` + themeLeakColor + `; background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
scale > trough > slider:hover { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
scale > trough > slider:active { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
scale > trough > slider:disabled { background-image: linear-gradient(` + themeLeakColor + `, ` + themeLeakColor + `); }
`

// TestAudioFileSeekPaint: the seek bar of an audio file (not a voice
// note) is painted by the app alone: a flat 4 px track without a frame
// and a flat green knob, in sent and received bubbles, both themes, also
// hovered, dragged and before the file is there.
func TestAudioFileSeekPaint(t *testing.T) {
	const knobOff = "#8b939e"
	knobs := map[bool]string{false: themeAccent("light"), true: "#00a884"}
	track := map[bool]string{false: "#b0b6bf", true: "#4a5565"}
	for _, dark := range []bool{true, false} {
		for _, fromMe := range []bool{true, false} {
			t.Run(fmt.Sprintf("dark=%v/sent=%v", dark, fromMe), func(t *testing.T) {
				knob := knobs[dark]
				registerPlayerForTest(t)
				resetActive(t)
				themeLeakProbe(t, audioSeekProbe)
				fb := m4Fake(t, 20*time.Millisecond)
				h := mediaContext(fb).host()
				a := newAudioPart(h).(*audioPart)
				bubble := gtk.NewBox(gtk.OrientationVertical, 0)
				bubble.AddCSSClass("bubble")
				if fromMe {
					bubble.AddCSSClass("out")
				} else {
					bubble.AddCSSClass("in")
				}
				bubble.Append(a.Root())
				win := showInWindow(t, bubble)
				if dark {
					win.AddCSSClass("dark")
				}
				css := newCSSManager(gtk.BaseWidget(win).Display(), "", "")
				if err := css.start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(css.stop)
				msg := m4Message(t, fb, fake.M4ChatID, fake.M4MsgAudio)
				msg.FromMe = fromMe
				if !a.Bind(BubbleBinding{Host: h, Msg: msg}) {
					t.Fatal("audio part did not bind")
				}
				t.Cleanup(a.Unbind)
				if a.root.HasCSSClass("voice") {
					t.Fatal("the fixture is a voice note")
				}
				dir := t.TempDir()
				check := func(state, knobColor string) {
					t.Helper()
					pumpFor(300 * time.Millisecond) // the theme animates the knob's state changes
					pumpFrames(t, win, 2)
					img, err := paintedNRGBA(a.seek, dir)
					if err != nil {
						t.Fatalf("%s: %v", state, err)
					}
					if n := img.leak(); n > 0 {
						t.Fatalf("%s: %d pixels of the seek bar are painted by the theme's scale rules", state, n)
					}
					trough, slider := findCSS(a.seek, "trough"), findCSS(a.seek, "slider")
					if trough == nil || slider == nil {
						t.Fatalf("%s: no trough or slider", state)
					}
					tr, _ := paintRectIn(trough, a.seek)
					if tr.Dy() != 4 {
						t.Fatalf("%s: the track is %d px high, want 4 (no frame)", state, tr.Dy())
					}
					// The track right of the knob, the full height of it.
					bar := image.Rect(tr.Max.X-40, tr.Min.Y, tr.Max.X-10, tr.Max.Y)
					if !img.all(bar, rgbHex(track[dark]), 2) {
						t.Fatalf("%s: track is %v, want %s", state, img.at(bar.Min.X, bar.Min.Y+1), track[dark])
					}
					// The knob (12 px, half of it left of the bar at position 0).
					sl, _ := paintRectIn(slider, a.seek)
					if sl.Dx() != 12 || sl.Dy() != 12 {
						t.Fatalf("%s: knob is %dx%d, want 12x12", state, sl.Dx(), sl.Dy())
					}
					mid := image.Rect(sl.Min.X+7, sl.Min.Y+3, sl.Max.X-2, sl.Max.Y-3)
					if !img.all(mid, rgbHex(knobColor), 2) {
						t.Fatalf("%s: knob is %v, want %s", state, img.at(mid.Min.X+1, mid.Min.Y+2), knobColor)
					}
				}
				if !a.seek.Sensitive() {
					t.Fatal("seek bar of a ready file is not sensitive")
				}
				check("rest", knob)
				// The stock rules key on the knob's own state.
				sl := gtk.BaseWidget(findCSS(a.seek, "slider"))
				sl.SetStateFlags(gtk.StateFlagPrelight, false)
				check("hover", knob)
				sl.SetStateFlags(gtk.StateFlagActive, false)
				check("dragged", knob)
				sl.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
				a.seek.SetSensitive(false)
				check("not ready", knobOff)
			})
		}
	}
}
