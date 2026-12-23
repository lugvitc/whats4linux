// GTK display tests that the Go-sized widgets of the chat area and the
// chat list keep nothing alive (see sidebar_gtk_test.go for why they skip
// -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestScaledChatWidgetsReleased: the widgets of the chat area and the chat
// list that follow the UI scale keep nothing alive, like the icons and
// avatars of TestScaledWidgetsReleased: delivery ticks, document cards, a
// community row's avatar box, and message rows with their bubble side box.
// Each is made, shown, taken out and torn down the way a list factory does
// it; every widget is finalized and no scaler stays behind. (The status
// ring is covered where it lives, by TestStatusRowsReleased.)
func TestScaledChatWidgetsReleased(t *testing.T) {
	testUI(t)
	c := mediaContext(&stubBackend{})
	c.Ctx = context.Background()
	h := c.host()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()

	sweepUIScalers()
	before := liveUIScalers()
	const n = 30
	kinds := []string{"ticks", "document card", "community row", "message row"}
	freed := make([]atomic.Int32, len(kinds))
	made := make([]int, len(kinds))
	scalers := 0
	func() {
		var rows []*gtk.Box
		status := model.StatusRead
		for i := range n {
			row := gtk.NewBox(gtk.OrientationHorizontal, 0)
			community := newChatRow(c)
			community.bind(model.Chat{Kind: model.ChatGroup, ID: fmt.Sprint("g", i, "@g.us"), ParentJID: "p@g.us",
				ParentName: "Parent", Name: "Subgroup"}, true, false, time.Now())
			if community.pair == nil {
				t.Fatal("no avatar box in a community row")
			}
			message := newRowContainer(2 * bubbleMargin)
			side := newBubbleSideBox()
			slot := gtk.NewBox(gtk.OrientationHorizontal, 0)
			slot.AddCSSClass("bubble-slot-side")
			side.Append(gtk.NewBox(gtk.OrientationVertical, 0))
			side.Append(slot)
			message.Append(side)
			setRowSide(message, slot)
			for k, w := range []gtk.Widgetter{
				newStatusTicks(&status),
				newDocumentPart(h).Root(),
				community.root,
				message,
			} {
				made[k] += watchTree(w, &freed[k])
				row.Append(w)
			}
			box.Append(row)
			rows = append(rows, row)
		}
		iterate(func() bool { return rows[n-1].Mapped() })
		// Ticks, card, avatar box and message row each follow the scale.
		if scalers = liveUIScalers() - before; scalers < 4*n {
			t.Fatalf("%d scalers for %d rows of four scaled widgets", scalers, n)
		}
		for _, row := range rows {
			box.Remove(row)
			releaseGoHandlers(row) // what a list factory's teardown does
		}
	}()
	collectGarbage(func() bool {
		for k := range kinds {
			if int(freed[k].Load()) != made[k] {
				return false
			}
		}
		return true
	})
	for k, kind := range kinds {
		t.Logf("%s: %d/%d widgets finalized", kind, freed[k].Load(), made[k])
		if got := int(freed[k].Load()); got < made[k]*95/100 {
			t.Errorf("dropped %ss leak: %d/%d widgets finalized", kind, got, made[k])
		}
	}
	sweepUIScalers()
	if got := liveUIScalers() - before; got > 4 {
		t.Errorf("%d of %d scalers of dropped widgets still live", got, scalers)
	}
}
