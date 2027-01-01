// GTK display tests (see sidebar_gtk_test.go for why they skip -race), and
// pictures of the card for looking at, written into $W4L_SHOTS_DIR.

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callSoundTexts returns the texts below the state of the call.
func callSoundTexts(u *ui) (texts []string, warn bool) {
	walkTestWidgets(callTestOverlay(u).root, func(w gtk.Widgetter) {
		if l, ok := w.(*gtk.Label); ok && l.HasCSSClass("call-extra-line") && l.Visible() {
			texts = append(texts, l.Text())
			warn = warn || l.HasCSSClass("warn")
		}
	})
	return texts, warn
}

// The headset is unplugged during a call, then nothing works, then the user
// picks a speaker.
func TestCallSoundLinesOnTheCard(t *testing.T) {
	b := newCallSheetBackend(t)
	shows := func(name, want string, warn bool) uiStep {
		return uiStep{name, func(u *ui) bool {
			texts, warned := callSoundTexts(u)
			if want == "" {
				return len(texts) == 0
			}
			return len(texts) == 1 && texts[0] == want && warned == warn
		}}
	}
	do := func(name string, f func()) uiStep { return camDo(name, func(*ui) { f() }) }
	shots := os.Getenv("W4L_SHOTS_DIR")
	for _, theme := range []string{"dark", "light"} {
		for _, pc := range []int{100, 150} {
			if shots == "" && (theme != "dark" || pc != 100) {
				continue
			}
			w, h := 900, 700
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", w, h))
			save := func(name string) []uiStep {
				if shots == "" {
					return nil
				}
				return steps(sbStepPainted(10), uiStep{"save " + name, func(u *ui) bool {
					file := filepath.Join(shots, fmt.Sprintf("sound-%s-%s-%d.png", name, theme, pc))
					if saveWidgetPNG(u.window, w, h, file) != nil {
						return false // between two paints
					}
					box, ok := callTestOverlay(u).root.ComputeBounds(u.window)
					if ok {
						ok = cropPNG(file, file, image.Rect(int(box.X())-8, int(box.Y())-8, int(box.X()+box.Width())+8, int(box.Y()+box.Height())+8)) == nil
					}
					return ok
				}})
			}
			runUISteps(t, b, Options{Theme: theme}, steps(
				patient(stepLoaded, 3), sbStepScale(pc), stepOpenSlow(fake.M6CallPeerID), sbStepNoPointer,
				do("ring", func() { b.SimulateIncomingCall(fake.M6CallPeerID) }),
				uiStep{"ringing", func(u *ui) bool { return b.CurrentCall().State == model.CallStateRinging }},
				do("unplugged while it rings", func() { b.SimulateDeviceLost(true, true) }),
				shows("not said yet", "", false),
				do("answer", func() { _ = b.AnswerCall("") }),
				shows("headset", "Your headset went away. Using the system's default.", false), save("1-headset"),
				do("only the speaker", func() { b.SimulateDeviceLost(false, true) }),
				shows("speaker", "Your speaker went away. Using the system's default.", false), save("2-speaker"),
				do("no speaker", func() { b.SimulateSpeakerError(true) }),
				shows("nothing works", "No speaker works: you can't hear the others", true), save("3-none"),
				do("pick one", func() { _ = b.SetAudioOutput("") }),
				shows("works", "", false),
				do("hang up", func() { _ = b.HangUp("") }),
				uiStep{"over", func(u *ui) bool { return b.CurrentCall().State == model.CallStateIdle }},
				sbStepScale(100))...)
		}
	}
}
