// Where calls are placed from, for looking at: the chat header, the Calls
// tab's history and its dial page, light and dark, written into
// $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallPlacesShots

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callPlacesBackend is the fake m6 scenario with a call history that has
// voice and video calls.
type callPlacesBackend struct{ callSheetBackend }

func (b callPlacesBackend) CallHistory(string, int) ([]model.CallRecord, error) {
	now := time.Now()
	rec := func(id, dir, state string, video bool, ago time.Duration) model.CallRecord {
		return model.CallRecord{ID: id, Direction: dir, State: state, Video: video, PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID,
			StartedAt: now.Add(-ago), EndedAt: now.Add(-ago + time.Minute)}
	}
	return []model.CallRecord{
		rec("1", "outgoing", "ended", true, time.Minute),
		rec("2", "outgoing", "ended", false, 5*time.Minute),
		rec("3", "incoming", "missed", true, 30*time.Hour),
		rec("4", "incoming", "missed", true, 30*time.Hour+time.Minute),
		rec("5", "incoming", "ended", false, 60*time.Hour),
	}, nil
}
func (b callPlacesBackend) CallFavorites() ([]string, error)   { return []string{fake.M6CallPeerID}, nil }
func (b callPlacesBackend) SetCallFavorite(string, bool) error { return nil }
func (b callPlacesBackend) DeleteCalls([]string, bool) error   { return nil }

func TestCallPlacesShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{1280, 800, 100}, {701, 498, 100}, {1000, 800, 150}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			save := func(name string) []uiStep {
				return steps(sbStepPainted(20), uiStep{"save " + name, func(u *ui) bool {
					path := filepath.Join(dir, fmt.Sprintf("place-%s-%s-%dx%d-%d.png", name, theme, sz.w, sz.h, sz.pc))
					if err := saveWidgetPNG(u.window, sz.w, sz.h, path); err != nil {
						failf("%v", err)
					}
					return true
				}})
			}
			runUISteps(t, callPlacesBackend{newCallSheetBackend(t)}, Options{Theme: theme}, steps(
				patient(stepLoaded, 3), sbStepScale(sz.pc), stepOpenSlow(fake.M6CallPeerID), sbStepNoPointer,
				save("1-header"), stepTab(callsTabID),
				uiStep{"history", func(u *ui) bool { return len(visibleCalls(u.c.host()).recent) > 0 }},
				save("2-history"),
				camDo("dial page", func(u *ui) { visibleCalls(u.c.host()).dial() }), save("3-dial-empty"),
				camDo("number", func(u *ui) {
					walkTestWidgets(u.contentPage.cur.Body, func(w gtk.Widgetter) {
						if e, ok := w.(*gtk.Entry); ok {
							e.SetText("+91 98000 60100")
						}
					})
				}), save("4-dial-number"),
				stepTab(tabChats), sbStepScale(100))...)
		}
	}
}
