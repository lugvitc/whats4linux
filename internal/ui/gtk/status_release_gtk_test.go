// GTK display tests that dropped Status rows are freed (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"sync/atomic"
	"testing"
)

// TestStatusRowsReleased: the Status list builds its rows again on every
// change (a new update, a viewed one, the prune timer). The rows it drops
// are freed with everything in them, and the widgets in them that follow
// the UI scale (ring, avatar, preview) leave no scaler behind: the number
// of live scalers is the same after any number of renders.
//
// Before, the ring's draw func held the ring box it sits in: draw funcs are
// roots of gotk4's registry, so the row's widgets from the ring box down
// were never freed and their scalers piled up with every render.
func TestStatusRowsReleased(t *testing.T) {
	sc := chatScene{"m5", "", 1280, 800, 100, true}
	var freed atomic.Int32
	watched, rows := 0, 0
	var before, after int
	gone := func() bool { return int(freed.Load()) == watched }
	runChatScene(t, sc, steps(
		stepTab(statusTabID),
		uiStep{"rows shown", func(u *ui) bool {
			tab := statusTabIn(u)
			return tab != nil && len(tab.rings) > 1 && tab.rings[0].Mapped()
		}},
		stepSettled(5),
		uiStep{"watch the rows, render again", func(u *ui) bool {
			tab := statusTabIn(u)
			collectGarbage(func() bool { return false })
			sweepUIScalers()
			before = liveUIScalers()
			rows = len(tab.rows)
			for _, r := range tab.rows {
				watched += watchTree(r, &freed)
			}
			for range 5 {
				tab.render()
			}
			if len(tab.rows) != rows {
				failf("%d rows after rendering again, %d before", len(tab.rows), rows)
			}
			return true
		}},
		stepSettled(10),
		uiStep{"collect", func(u *ui) bool {
			collectGarbage(gone)
			return true
		}},
		stepSettled(5),
		uiStep{"collect again", func(u *ui) bool {
			collectGarbage(gone)
			sweepUIScalers()
			after = liveUIScalers()
			return true
		}},
	)...)
	t.Logf("%d of %d widgets of the first %d rows freed; live scalers %d before, %d after five more renders",
		freed.Load(), watched, rows, before, after)
	if got := int(freed.Load()); got < watched*95/100 {
		t.Errorf("dropped status rows leak: %d of %d widgets freed", got, watched)
	}
	if after > before {
		t.Errorf("%d live scalers after five more renders of the same rows, %d before", after, before)
	}
}
