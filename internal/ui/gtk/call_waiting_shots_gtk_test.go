// The call card while somebody else calls, for looking at, written into
// $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallWaitingShots

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallWaitingShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{1280, 800, 100}, {701, 498, 100}, {900, 800, 150}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			b := newCallSheetBackend(t)
			all := steps(patient(stepLoaded, 3), sbStepScale(sz.pc), stepOpenSlow(fake.M6CallPeerID), sbStepNoPointer)
			for i, name := range []string{"06-active-voice", "11-both-landscape", "01-ringing-voice", "group"} {
				st := callSheetState{name: name}
				for _, x := range callSheetStates() {
					if x.name == name {
						st = x
					}
				}
				if name == "group" {
					st.call = model.Call{ChatJID: fake.GroupChatID, State: model.CallStateActive, Direction: model.CallIncoming,
						Group: &model.CallGroup{JID: fake.GroupChatID, Caller: "Ana", People: []model.CallPerson{{ID: "1", Name: "Ana", State: model.CallPersonJoined}}}}
				}
				second := &model.SecondCall{ID: fmt.Sprint("second", i), PeerJID: fake.GroupChatID + "x", Name: "Maximiliane Featherstonehaugh-Cholmondeley", Video: i%2 == 1}
				file := fmt.Sprintf("%d-%s-%s-%dx%d-%d.png", i, name, theme, sz.w, sz.h, sz.pc)
				all = append(all, uiStep{name, func(u *ui) bool {
					st.call.Second = second
					callSheetShow(u, b, st, fmt.Sprint("waiting", i), uint64(i+1))
					return true
				}}, sbStepPainted(6), uiStep{"save " + file, func(u *ui) bool {
					win := filepath.Join(dir, "win-"+file)
					if saveWidgetPNG(u.window, sz.w, sz.h, win) != nil {
						return false // between two paints
					}
					box, ok := callTestOverlay(u).root.ComputeBounds(u.window)
					if !ok || box.Y() < 0 {
						failf("%s: the card has no place in the window", file)
						return true
					}
					if err := cropPNG(win, filepath.Join(dir, "card-"+file), image.Rect(int(box.X())-8, int(box.Y())-8,
						int(box.X()+box.Width())+8, int(box.Y()+box.Height())+8)); err != nil {
						failf("%v", err)
					}
					return true
				}})
			}
			runUISteps(t, b, Options{Theme: theme}, append(all, sbStepScale(100)...)...)
		}
	}
}
