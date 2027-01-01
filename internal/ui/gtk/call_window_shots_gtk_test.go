// The window of a video call, for looking at: with 1 to 12 people, wide and
// narrow, light and dark, and the card beside it, written into $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallWindowShots

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callWindowSheet is a group video call with n people. Every fourth has no
// camera on when some do not, and one in five holds a phone upright.
func callWindowSheet(n, off int) groupSheetState {
	names := []string{"Dad", "Mummy", "Rohit Bhaiya", "Alexandra von Hohenstein-Zollern", "Priya", "Sam", "Noor", "Lee", "Ana", "Bo", "Cy", "Di"}
	g := &model.CallGroup{JID: fake.GroupChatID}
	st := groupSheetState{name: fmt.Sprintf("w%02d-%d", n, off)}
	for i := range n {
		g.People = append(g.People, model.CallPerson{ID: fmt.Sprint(i), JID: fmt.Sprintf("49170000%04d@s.whatsapp.net", i),
			Name: names[i], State: model.CallPersonJoined})
		size := [2]int{640, 480}
		if i%5 == 1 {
			size = [2]int{360, 640}
		}
		if i >= n-off {
			size = [2]int{-1, 0}
		}
		st.cams = append(st.cams, size)
	}
	st.call = model.Call{PeerJID: fake.GroupChatID, ChatJID: fake.GroupChatID, State: model.CallStateActive, Direction: model.CallIncoming, Video: true, Group: g}
	return st
}

// callWindowShown waits until the window has been painted n times.
func callWindowShown(n int) uiStep {
	frames, last := 0, (*callWindow)(nil)
	return uiStep{"the window is painted", func(u *ui) bool {
		w := callCtlOf(u.c.host()).win
		if w == nil {
			failf("no window")
			return false
		}
		clock := w.win.FrameClock()
		if clock == nil {
			return false
		}
		if w != last {
			last, frames = w, 0
			gdk.BaseFrameClock(clock).ConnectAfterPaint(func() { frames++ })
		}
		w.win.QueueDraw()
		return frames >= n
	}}
}

// callWindowPin gives the window this size, whatever the compositor would.
func callWindowPin(w *callWindow, width, height int) {
	w.win.SetResizable(false)
	w.win.SetDefaultSize(width, height)
	gtk.BaseWidget(w.win.Child()).SetSizeRequest(width, height)
}

func TestCallWindowShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	states := []groupSheetState{callWindowSheet(1, 0), callWindowSheet(2, 0), callWindowSheet(4, 0), callWindowSheet(5, 2), callWindowSheet(9, 0),
		callWindowSheet(9, 6), callWindowSheet(12, 0)}
	broken := callWindowSheet(4, 1)
	broken.name = "w-broken"
	broken.cams[1] = [2]int{}
	broken.call.Group.People[2].VideoError = true
	broken.call.Muted = true
	states = append(states, broken)
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{960, 640, 100}, {420, 760, 100}, {1024, 700, 150}} {
			if theme == "light" && sz.w != 960 {
				continue // the window is the same in both
			}
			t.Setenv("W4L_TEST_WINDOW", "1000x800")
			b := newGroupSheetBackend(t)
			all := steps(patient(stepLoaded, 3), sbStepScale(sz.pc), stepOpenSlow(fake.GroupChatID), sbStepNoPointer)
			for i, st := range states {
				path := func(part string) string {
					return filepath.Join(dir, fmt.Sprintf("%s-%s-%s-%dx%d-%d.png", part, st.name, theme, sz.w, sz.h, sz.pc))
				}
				card := func(part string) []uiStep {
					return steps(sbStepPainted(5), uiStep{"save the card", func(u *ui) bool {
						return saveWidgetPNG(u.window, 1000, 800, path(part)) == nil
					}})
				}
				all = append(all, camDo(st.name, func(u *ui) { groupSheetShow(u, b, st, fmt.Sprintf("s-%d", i)) }))
				all = append(all, card("card")...)
				all = append(all, camDo("open "+st.name, func(u *ui) {
					ctl := callCtlOf(u.c.host())
					ctl.openWindow(ctl.shown)
					callWindowPin(ctl.win, sz.w, sz.h)
				}), callWindowShown(20), uiStep{"save " + st.name, func(u *ui) bool {
					w := callCtlOf(u.c.host()).win.win
					return saveWidgetPNG(w, w.Width(), w.Height(), path("window")) == nil
				}})
				all = append(append(all, card("beside")...), camDo("close", func(u *ui) { callCtlOf(u.c.host()).closeWindow() }))
			}
			runUISteps(t, b, Options{Theme: theme}, append(all, sbStepScale(100)...)...)
		}
	}
}
