// Call links, for looking at: the dialogs, the card while we wait and while
// others do, and the Calls tab, light and dark, written into $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallLinkShots

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// linkShotsBackend also has somebody to call.
type linkShotsBackend struct{ linkLogBackend }

func (linkShotsBackend) ShareableContacts(context.Context) ([]model.Contact, error) {
	return []model.Contact{{JID: callTestAlice, FullName: "Alice"}, {JID: "12345@s.whatsapp.net", FullName: "Jamie"}}, nil
}
func (linkShotsBackend) SendContactCard(context.Context, string, model.Contact) (model.Message, error) {
	return model.Message{}, nil
}

func TestCallLinkShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	slow := make(chan struct{})
	defer close(slow)
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{1280, 800, 100}, {701, 498, 100}, {1000, 800, 150}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			b, _, _ := linkTestSetup(t)
			var d *callLinkDialog
			var n *newCallLinkDialog
			save := func(name string) []uiStep {
				return steps(sbStepPainted(20), uiStep{"save " + name, func(u *ui) bool {
					path := filepath.Join(dir, fmt.Sprintf("link-%s-%s-%dx%d-%d.png", name, theme, sz.w, sz.h, sz.pc))
					return saveWidgetPNG(u.window, sz.w, sz.h, path) == nil // else between two paints
				}})
			}
			// join opens the dialog of a link about which WhatsApp says info or err.
			join := func(name string, info model.CallLinkInfo, err error, page string) []uiStep {
				return steps(camDo(name, func(u *ui) {
					b.is(info)
					b.setErr("link:look", err)
					d = showCallLinkDialog(u.c.host(), linkTestVoice)
				}), uiStep{page, func(u *ui) bool { return d.pages.VisibleChildName() == page }}, save(name))
			}
			done := camDo("close", func(u *ui) { callLinkStateOf(u.c.host()).modal.close() })
			card := func(name string, c model.Call) []uiStep {
				return steps(camDo(name, func(u *ui) { b.emit(c) }),
					uiStep{"card", func(u *ui) bool {
						o := callTestOverlay(u)
						return o.status.Text() == callStatusText(c) && len(o.guests.rows) == len(c.Waiting)
					}}, save(name))
			}
			many := guestsTestCall("Jörg", "Maximiliane Konstantinopolska", "Eve", "Ben", "Zoe")
			many.Waiting = slices.Insert(many.Waiting, 1, model.CallPerson{ID: "g", Name: "Elin Konstantinopolska", Guest: true}, model.CallPerson{ID: "h", Guest: true})
			gate := make(chan struct{})
			b.setGate("link:look", gate)
			runUISteps(t, linkShotsBackend{linkLogBackend{b, true}}, Options{Theme: theme, Width: sz.w, Height: sz.h}, steps(
				patient(stepLoaded, 3), sbStepScale(sz.pc), stepOpenSlow(callTestAlice), sbStepNoPointer,
				join("01-looking", model.CallLinkInfo{}, nil, "loading"),
				camDo("answered", func(u *ui) { b.setGate("link:look", nil); close(gate) }),
				uiStep{"ready", func(u *ui) bool { return d.info != nil }}, done,
				join("02-voice", model.CallLinkInfo{Creator: "Nora Lind"}, nil, "ready"), done,
				join("03-video", model.CallLinkInfo{Creator: "Nora Alexandra Lind-Bergström from the long evening choir of Uppsala", Video: true, Approval: true}, nil, "ready"),
				camDo("refused", func(u *ui) {
					b.setErr("link:join", model.ErrCallFull)
					d.camera.sw.SetActive(true)
					d.join.Emit("clicked")
				}),
				uiStep{"error", func(u *ui) bool { return d.errLabel.Visible() }}, save("04-full"), done,
				join("05-expired", model.CallLinkInfo{}, model.ErrCallLinkInvalid, "failed"), done,
				join("06-offline", model.CallLinkInfo{}, model.ErrOffline, "failed"), done,
				camDo("new link", func(u *ui) { n = openNewCallLink(u.c.host()) }), save("07-new"),
				camDo("make it", func(u *ui) { n.create(true) }),
				uiStep{"made", func(u *ui) bool { return n.pages.VisibleChildName() == "made" }}, save("08-made"), done,
				card("09-we-wait", linkTestCall(model.CallStateWaitingRoom, linkTestVideoCall)),
				card("10-one-waits", guestsTestCall("Jörg von der Alten-Mühle")),
				card("11-many-wait", many),
				camDo("let one in", func(u *ui) {
					b.setGate("link:admit:id-Jörg:true", slow)
					guestsTestRow(u, "Jörg").letIn.Emit("clicked")
				}), save("14-letting-in"),
				camDo("not clear", func(u *ui) {
					b.setErr("link:admit:g:false", model.ErrCallUnclear)
					guestsTestRow(u, "Elin Konstantinopolska").decline.Emit("clicked")
				}),
				uiStep{"told", func(u *ui) bool { return callTestToast(u) != "" }}, save("15-unclear"),
				camDo("who is in", func(u *ui) {
					in := guestsTestCall()
					in.Group.People = append(in.Group.People, model.CallPerson{ID: "g", Name: "Elin Konstantinopolska-Lindgren", Guest: true, State: model.CallPersonJoined})
					b.emit(in)
					callTestOverlay(u).people.toggle.Emit("clicked")
				}), save("16-guest-in"),
				camDo("over", func(u *ui) { b.emit(model.Call{ID: linkTestID, State: model.CallStateIdle}) }),
				stepTab(callsTabID),
				uiStep{"history", func(u *ui) bool { return len(visibleCalls(u.c.host()).recent) > 0 }}, save("12-tab"),
				camDo("new call", func(u *ui) { visibleCalls(u.c.host()).setMode(callsNew) }), save("13-tab-new"),
				stepTab(tabChats), sbStepScale(100))...)
		}
	}
}
