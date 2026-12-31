// The call card while screens are shared, for looking at, light and dark,
// written into $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallScreenShots

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestCallScreenShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	call := func(mod func(*model.Call)) callSheetState {
		c := model.Call{PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID, State: model.CallStateActive, Direction: model.CallIncoming, Video: true, VideoActive: true}
		mod(&c)
		return callSheetState{call: c, frame: [2]int{1280, 720}}
	}
	states := map[string]callSheetState{
		"1-idle":    call(func(c *model.Call) { c.CameraOn = true }),
		"2-sharing": call(func(c *model.Call) { c.Sharing = true }),
		"3-both":    call(func(c *model.Call) { c.Sharing, c.PeerSharing = true, true }),
		"4-group": call(func(c *model.Call) {
			c.CameraOn, c.ChatJID = true, fake.M6GroupID
			c.Group = &model.CallGroup{JID: fake.M6GroupID, People: []model.CallPerson{
				{ID: "1", Name: "Alice", State: model.CallPersonJoined, Sharing: true, Video: true},
				{ID: "2", Name: "Bartholomew Featherstonehaugh", State: model.CallPersonJoined, Sharing: true}}}
		}),
	}
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{1000, 800, 100}, {701, 498, 100}, {900, 800, 150}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			save := func(name string) []uiStep {
				return steps(sbStepPainted(20), uiStep{"save " + name, func(u *ui) bool {
					path := filepath.Join(dir, fmt.Sprintf("screen-%s-%s-%dx%d-%d.png", name, theme, sz.w, sz.h, sz.pc))
					return saveWidgetPNG(u.window, sz.w, sz.h, path) == nil // else between two paints
				}})
			}
			b := newCallSheetBackend(t)
			all := steps(patient(stepLoaded, 3), sbStepScale(sz.pc), stepOpenSlow(fake.M6CallPeerID), sbStepNoPointer)
			for i, name := range []string{"1-idle", "2-sharing", "3-both", "4-group"} {
				all = append(all, camDo(name, func(u *ui) { callSheetShow(u, b, states[name], name, uint64(i+1)) }))
				all = append(all, save(name)...)
			}
			all = append(all, camDo("sharing", func(u *ui) { callSheetShow(u, b, states["2-sharing"], "again", 9) }),
				camDo("settings", func(u *ui) { openSettings(u.c.host()) }), sbStepPainted(40))
			all = append(all, save("5-settings-over-it")...)
			all = append(all, camDo("back", func(u *ui) { u.fullPages.close("") }), sbStepPainted(40),
				camDo("question", func(u *ui) {
					callSheetShow(u, b, states["1-idle"], "last", 10)
					callCtlOf(u.c.host()).askForScreen()
				}))
			all = append(all, save("6-question")...)
			all = append(all, camDo("no", func(u *ui) { hubOf(u.c.host()).confirm.close(false) }))
			runUISteps(t, b, Options{Theme: theme}, append(all, sbStepScale(100)...)...)
		}
	}
}
