// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// A dialog lies over the card, so a toast tells of who calls or wants to join
// meanwhile. Without one the card is enough.
func TestCallNewsUnderADialog(t *testing.T) {
	b, s, _ := addTestSetup(t)
	s.active = true
	call := camCall(model.CallStateActive, nil)
	second := func(id, peer string) uiStep {
		return camDo(id+" calls", func(u *ui) { b.emit(waitingTestWith(call, waitingTestSecond(id, peer, false))) })
	}
	rings := func(id string) uiStep {
		return uiStep{id + " waits", func(u *ui) bool { return callCtlOf(u.c.host()).secondID == id }}
	}
	toast := func(want string) uiStep { return camWaitFor("toast", callTestToast, want) }
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepSelf,
		addTestOpen(b, call),
		second("b", callTestBob), rings("b"), toast("Bob is calling"),
		camDo("closed", func(u *ui) {
			u.c.toast("")
			groupTestDialog(u).modal.close()
			b.emit(call)
		}),
		uiStep{"he gave up", func(u *ui) bool { return callCtlOf(u.c.host()).call.Second == nil }},
		second("b2", callTestBob), rings("b2"), toast(""),
	)...)
}

// The scrim of the dialog does not dim the toast.
func TestToastOverADialog(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("twice", func(u *ui) {
			for range 2 {
				d := openNewCallLink(u.c.host())
				above := false
				for w := d.modal.scrim.NextSibling(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
					above = above || pollSameWidget(w, u.toastBox)
				}
				if !above {
					failf("the toast is under the dialog")
				}
				d.modal.close()
				if !pollSameWidget(u.toastBox.Parent(), u.surface) || !u.toastBox.CanFocus() {
					failf("the toast is not as before")
				}
			}
		}),
	)...)
}

func TestCallGuestsUnderADialog(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	var d *newCallLinkDialog
	waits := func(n int) uiStep {
		return uiStep{"wait", func(u *ui) bool { return len(callCtlOf(u.c.host()).guests.told) == n }}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("in a call", func(u *ui) { b.emit(guestsTestCall()) }),
		uiStep{"active", func(u *ui) bool { return callInProgress(callCtlOf(u.c.host()).call) }},
		camDo("a dialog", func(u *ui) { d = openNewCallLink(u.c.host()) }),
		camDo("one asks", func(u *ui) { b.emit(guestsTestCall("ben")) }), waits(1),
		camWaitFor("told", callTestToast, "ben wants to join the call"),
		camDo("closed", func(u *ui) {
			u.c.toast("")
			d.modal.close()
			b.emit(guestsTestCall("ben", "ana"))
		}), waits(2),
		camWaitFor("the card says it", callTestToast, ""),
		guestsTestWait("2 people want to join the call | ben | ana"),
	)...)
}
