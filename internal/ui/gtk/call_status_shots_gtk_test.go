// The call card with everything it says about how the call is going, for looking
// at: one PNG of the window and one of the card each, light and dark, written
// into $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallStatusShots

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

type statusShot struct {
	name     string
	call     model.Call
	speaking []string
	list     bool // everybody is listed
}

func statusShots() []statusShot {
	const joined = model.CallPersonJoined
	long := "Alexandra Konstantinopoulou-Featherstonehaugh"
	two := func(change func(*model.Call)) model.Call {
		c := model.Call{PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID, Direction: model.CallOutgoing, State: model.CallStateActive}
		change(&c)
		return c
	}
	group := func(video bool, quality string) model.Call {
		p := func(name string, camera, muted bool) model.CallPerson {
			return model.CallPerson{ID: name, JID: "4917012345" + fmt.Sprint(len(name)) + "@s.whatsapp.net", Name: name, State: joined, Video: video && camera, Muted: muted}
		}
		return two(func(c *model.Call) {
			c.Video, c.VideoActive, c.Quality = video, video, quality
			c.ChatJID, c.PeerJID, c.Name = fake.GroupChatID, fake.GroupChatID, "Weekend trip"
			c.Group = &model.CallGroup{JID: fake.GroupChatID, People: []model.CallPerson{
				p("Ana", true, false), p("Ben", true, true), p(long, true, true), p("Dov", false, false),
				{ID: "Eva", JID: "49170999@s.whatsapp.net", Name: "Eva", State: model.CallPersonLeft}}}
		})
	}
	return []statusShot{
		{name: "1-weak", call: two(func(c *model.Call) { c.Quality = model.CallQualityWeak }), speaking: []string{fake.M6CallPeerID}},
		{name: "2-reconnecting", call: two(func(c *model.Call) { c.Quality = model.CallQualityReconnecting })},
		{name: "3-silent-muted-mic", call: two(func(c *model.Call) { c.Quality, c.MicError = model.CallQualitySilent, true })},
		{name: "4-peer-muted", call: two(func(c *model.Call) { c.PeerMuted = true })},
		{name: "5-long-name-muted", call: two(func(c *model.Call) {
			c.PeerMuted, c.Name, c.PeerJID, c.ChatJID = true, long, "4917055@s.whatsapp.net", "4917055@s.whatsapp.net"
		})},
		{name: "5b-on-hold", call: two(func(c *model.Call) { c.PeerOnHold = true })},
		{name: "5c-on-hold-long", call: two(func(c *model.Call) {
			c.PeerOnHold, c.Name, c.PeerJID, c.ChatJID = true, long, "4917055@s.whatsapp.net", "4917055@s.whatsapp.net"
		})},
		{name: "6-group-list", call: group(false, model.CallQualitySilent), speaking: []string{"Ana", "Dov"}, list: true},
		{name: "7-group-tiles", call: group(true, ""), speaking: []string{"Ana"}},
		{name: "8-group-tiles-list", call: group(true, model.CallQualityWeak), speaking: []string{"Ana", "Dov"}, list: true},
	}
}

func TestCallStatusShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{1280, 800, 100}, {1000, 1050, 150}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			b := newCallSheetBackend(t)
			all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.M6CallPeerID), sbStepNoPointer, sbStepScale(sz.pc))
			for i, st := range statusShots() {
				name := fmt.Sprintf("status-%s-%s-%d", st.name, theme, sz.pc)
				all = append(all, camDo(name, func(u *ui) {
					callSheetShow(u, b, callSheetState{call: st.call}, fmt.Sprint(name, i), 0)
					o := callTestOverlay(u)
					o.people.setOpen(st.list)
					o.voices.stop() // the demo backend does not know these people
					o.voices.show(st.speaking)
				}), sbStepPainted(40), uiStep{"save " + name, func(u *ui) bool {
					win := filepath.Join(dir, "win-"+name+".png")
					if saveWidgetPNG(u.window, sz.w, sz.h, win) != nil {
						return false // between two paints
					}
					box, ok := callTestOverlay(u).root.ComputeBounds(u.window)
					if !ok {
						failf("the card has no place in the window")
						return true
					}
					if err := cropPNG(win, filepath.Join(dir, "card-"+name+".png"), image.Rect(int(box.X())-8, int(box.Y())-8,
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
