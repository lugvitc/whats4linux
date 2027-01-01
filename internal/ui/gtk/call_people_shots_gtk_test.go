// People being added, reactions and raised hands on the call card, for looking
// at: light and dark, written into $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallPeopleShots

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

// manyPeople is a full call with raised hands, absent people and long names.
func manyPeople() []model.CallPerson {
	var out []model.CallPerson
	for i := range model.MaxGroupCall {
		p := model.CallPerson{ID: fmt.Sprint(i), JID: fmt.Sprintf("49170000%04d@s.whatsapp.net", i), Name: fmt.Sprintf("Person %02d", i), State: model.CallPersonJoined}
		switch {
		case i == 3:
			p.Name, p.HandRaised = "Alexandra von Hohenstein-Zollern-Sigmaringen", true
		case i == 9:
			p.HandRaised = true
		case i%10 == 4:
			p.State = model.CallPersonRinging
		case i%10 == 7:
			p.State, p.Name = model.CallPersonLeft, "Maximilian Featherstonehaugh-Cholmondeley"
		}
		out = append(out, p)
	}
	return out
}

func TestCallPeopleShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	find := func(name string) groupSheetState {
		for _, st := range groupSheetStates() {
			if st.name == name {
				return st
			}
		}
		t.Fatalf("no state %s", name)
		return groupSheetState{}
	}
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{1280, 800, 100}, {701, 498, 100}, {1280, 1000, 150}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			b := newGroupSheetBackend(t)
			save := func(name string, part func(u *ui) gtk.Widgetter) []uiStep {
				name = fmt.Sprintf("%s-%s-%d-%d", name, theme, sz.w, sz.pc)
				return steps(sbStepPainted(20), uiStep{"save " + name, func(u *ui) bool {
					win := filepath.Join(dir, "win-"+name+".png")
					if saveWidgetPNG(u.window, sz.w, sz.h, win) != nil {
						return false // between two paints
					}
					if r, ok := sbRectIn(part(u), u.window); ok {
						if err := cropPNG(win, filepath.Join(dir, "part-"+name+".png"), image.Rect(int(r.x)-8, int(r.y)-8, int(r.right())+8, int(r.bottom())+8)); err != nil {
							failf("%v", err)
						}
					}
					return true
				}})
			}
			card := func(u *ui) gtk.Widgetter { return callTestOverlay(u).root }
			side := func(u *ui) gtk.Widgetter { return u.sidebar.Root }
			dialog := func(u *ui) gtk.Widgetter { return groupTestDialog(u).modal.card }
			show := func(name string, mod func(*groupSheetState)) uiStep {
				st := find(name)
				g := *st.call.Group
				g.People = append([]model.CallPerson(nil), g.People...)
				st.call.Group = &g
				return camDo(name, func(u *ui) {
					if mod != nil {
						mod(&st)
					}
					groupSheetShow(u, b, st, "p-"+name)
				})
			}
			float := func(u *ui) {
				f := callTestOverlay(u).floats
				f.react("1", "Mummy", "❤️")
				f.react("2", "Alexandra von Hohenstein-Zollern-Sigmaringen", "😂")
				f.react("2", "Alexandra von Hohenstein-Zollern-Sigmaringen", "😂")
				f.add("3", "Alexandra von Hohenstein-Zollern-Sigmaringen raised their hand", callHandEmoji)
				f.react("", "You", "👍")
			}
			hands := func(st *groupSheetState) {
				st.call.HandRaised = true
				st.call.Group.People[1].HandRaised = true
			}
			add := func(u *ui) { callTestOverlay(u).extras.button("add-people").Emit("clicked") }
			runUISteps(t, b, Options{Theme: theme}, steps(
				patient(stepLoaded, 3), stepOpenSlow(fake.GroupChatID), sbStepNoPointer, sbStepScale(sz.pc),
				show("g04-active-voice", hands), camDo("float", float), save("1-voice", side),
				show("g10-four", hands), camDo("float", float), save("2-four", side),
				show("g05-active-voice-list", func(st *groupSheetState) { hands(st); st.call.Group.People = manyPeople() }),
				camDo("none float", func(u *ui) { callTestOverlay(u).floats.clear() }), save("3-many", card),
				camDo("the end", func(u *ui) {
					rows := callTestOverlay(u).people.rows
					adj := gtk.BaseWidget(gtk.BaseWidget(callTestOverlay(u).people.list).Parent()).Parent().(*gtk.ScrolledWindow).VAdjustment()
					adj.SetValue(adj.Upper())
					if len(rows) != model.MaxGroupCall {
						failf("%d rows", len(rows))
					}
				}), save("3-many-end", card),
				camDo("add to many", add), uiStep{"people", func(u *ui) bool { return groupTestDialog(u).loaded }}, save("4-full", dialog),
				camDo("shut", func(u *ui) { groupTestDialog(u).close() }),
				show("g04-active-voice", nil),
				camDo("add", add), uiStep{"people", func(u *ui) bool { return groupTestDialog(u).loaded }},
				camDo("pick", func(u *ui) {
					d := groupTestDialog(u)
					for i := range d.shown {
						if i%2 == 0 {
							d.toggle(i)
						}
					}
				}), save("5-add", dialog),
				camDo("search", func(u *ui) { groupTestDialog(u).search.SetText("a") }), save("6-search", dialog),
				camDo("shut", func(u *ui) { groupTestDialog(u).close() }),
				camDo("between two", func(u *ui) {
					ctl := callCtlOf(u.c.host())
					ctl.apply(model.Call{ID: "two", PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID, State: model.CallStateActive, Direction: model.CallOutgoing})
				}), camDo("float", func(u *ui) { callTestOverlay(u).floats.react("1", "Mummy", "❤️") }), save("7-two", side),
				camDo("quick bar", func(u *ui) {
					p := newReactionPicker(u.c.host())
					p.noAutohide = true
					p.open(callTestOverlay(u).extras.button(callActionReact), "", model.Message{})
				}), save("8-quick", side),
				camDo("over", func(u *ui) { callCtlOf(u.c.host()).reset() }), sbStepScale(100))...)
		}
	}
}
