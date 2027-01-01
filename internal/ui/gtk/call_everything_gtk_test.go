// The call card with all that the parts of it can say at once. With
// $W4L_SHOTS_DIR set it also writes pictures of it there.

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

func everythingStates() []callSheetState {
	person := func(id, name string, change func(p *model.CallPerson)) model.CallPerson {
		p := model.CallPerson{ID: id, Name: name, State: model.CallPersonJoined}
		change(&p)
		return p
	}
	none := func(*model.CallPerson) {}
	call := model.Call{PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID, State: model.CallStateActive, Direction: model.CallIncoming,
		Quality: model.CallQualityWeak, Muted: true, CameraError: true,
		SpeakerError: true, InputLost: true, MicError: true, HandRaised: true,
		Second: &model.SecondCall{ID: "second", PeerJID: fake.GroupChatID, Name: "Maximiliane Featherstonehaugh-Cholmondeley", Video: true}}
	two := call
	two.Video, two.VideoActive, two.PeerMuted, two.Sharing, two.PeerSharing = true, true, true, true, true
	group := call
	group.ChatJID, group.Video = fake.GroupChatID, true
	group.Waiting = []model.CallPerson{{ID: "g1", Name: "Guest with a name that is far too long for this card", Guest: true}, {ID: "g2", Name: "Ina"}}
	group.Group = &model.CallGroup{JID: fake.GroupChatID, Caller: "Ana", Link: true, People: []model.CallPerson{
		person("1", "Ana", func(p *model.CallPerson) { p.Muted, p.HandRaised = true, true }),
		person("2", "Ben", func(p *model.CallPerson) { p.Sharing = true }), person("3", "Cleo", none),
		person("4", "Dov", func(p *model.CallPerson) { p.State = model.CallPersonLeft }),
		person("5", "Eli", func(p *model.CallPerson) { p.State = model.CallPersonRinging }),
	}}
	return []callSheetState{{name: "two", call: two, frame: [2]int{1280, 720}}, {name: "group", call: group}}
}

// What the user has to be able to do stays in the smallest window, whatever
// else the card has to say.
func TestCallCardWithEverything(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	type size struct{ w, h, pc int }
	themes, sizes := []string{"light"}, []size{{701, 498, 100}, {701, 498, 80}, {1280, 900, 100}}
	if dir != "" {
		themes, sizes = []string{"light", "dark"}, append(sizes, size{1000, 1050, 150})
	}
	for _, theme := range themes {
		for _, sz := range sizes {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			b := newCallSheetBackend(t)
			all := steps(patient(stepLoaded, 3), sbStepScale(sz.pc), stepOpenSlow(fake.M6CallPeerID), sbStepNoPointer)
			for i, st := range everythingStates() {
				name := fmt.Sprintf("%s-%s-%dx%d-%d", st.name, theme, sz.w, sz.h, sz.pc)
				all = append(all, camDo(name, func(u *ui) { callSheetShow(u, b, st, "everything-"+st.name, uint64(i+1)) }),
					sbStepPainted(20), camDo("look at "+name, func(u *ui) {
						o := callTestOverlay(u)
						need := map[string]gtk.Widgetter{"hang up": o.hangUp, "mute": o.mute.btn, "answer the other": o.waiting.answer, "decline the other": o.waiting.reject}
						for what, w := range need {
							base := gtk.BaseWidget(w)
							box, ok := base.ComputeBounds(u.window)
							if !ok || !base.Mapped() || box.Y() < 0 || int(box.Y()+box.Height()) > sz.h || int(box.X()+box.Width()) > sz.w {
								t.Errorf("%s: %s is not in the window (%v, %v high)", name, what, box.Y(), box.Height())
							}
						}
						if sz.w < 1280 || st.call.Group == nil {
							return
						}
						if !o.guests.root.ChildVisible() || !o.guests.root.Mapped() {
							t.Errorf("%s: nobody sees who wants to join", name)
						}
					}), camDo("the size of "+name, func(u *ui) {
						if w, h := u.window.Width(), u.window.Height(); w > sz.w || h > sz.h {
							t.Errorf("%s: the window grew to %dx%d", name, w, h)
						}
					}))
				if dir == "" {
					continue
				}
				all = append(all, uiStep{"save " + name, func(u *ui) bool {
					win := filepath.Join(dir, "win-"+name+".png")
					if saveWidgetPNG(u.window, sz.w, sz.h, win) != nil {
						return false // between two paints
					}
					box, ok := callTestOverlay(u).root.ComputeBounds(u.window)
					if !ok {
						failf("the card has no place in the window")
						return true
					}
					if err := cropPNG(win, filepath.Join(dir, "card-"+name+".png"), image.Rect(max(0, int(box.X())-8), max(0, int(box.Y())-8),
						int(box.X()+box.Width())+8, min(sz.h, int(box.Y()+box.Height())+8))); err != nil {
						failf("%v", err)
					}
					return true
				}})
			}
			runUISteps(t, b, Options{Theme: theme}, append(all, sbStepScale(100)...)...)
		}
	}
}
