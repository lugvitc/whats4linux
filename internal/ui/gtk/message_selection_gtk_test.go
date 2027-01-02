//go:build !race

package gtkui

import (
	"context"
	"os"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func TestMessageSelectionForward(t *testing.T) {
	setupForward(t)
	registerStatus()
	registerChatInfo()
	fb := newM3(t)
	dir := os.Getenv("W4L_FORWARD_SHOTS")
	var d *forwardDialog
	var want []model.Message
	var targets []string
	runUISteps(t, fb, Options{Width: 1200, Height: 850, Theme: "dark"}, steps(
		patient(stepLoaded, 3), stepOpen(fake.M3DirectID),
		uiStep{"open via select messages", func(u *ui) bool {
			v := u.chatView
			for _, a := range chatHeaderMenuItems(u.c.Host(), v.ctl.chat) {
				if a.label == "Select messages" {
					a.run()
					break
				}
			}
			if v.selection == nil || v.input.root.Visible() || v.selection.forward.Sensitive() {
				failf("selection bar missing or active without messages")
				return true
			}
			v.selectMessages(false)
			return true
		}},
		uiStep{"preselect from bubble", func(u *ui) bool { return runAction(u, actionForward, fake.M3MsgOwnRecent) }},
		uiStep{"check second message", func(u *ui) bool {
			v := u.chatView
			s := v.selection
			s.selected[fake.M3MsgQuoteTarget] = true
			v.selectionChanged()
			want = v.selectedMessages()
			if len(want) != 2 || want[0].At.After(want[1].At) || !s.forward.Sensitive() {
				failf("selection order or actions incorrect: %d", len(want))
			}
			return true
		}},
		sbStepPainted(8), stepShot(dir, "multi-select"),
		uiStep{"open picker", func(u *ui) bool {
			v := u.chatView
			for _, w := range v.bound {
				if w.msg != nil && w.messageCheck != nil && w.messageCheck.Visible() && w.root.Width() > 0 && w.row.Width() < w.root.Width()-80 {
					failf("selection squeezed message row to %d of %d pixels", w.row.Width(), w.root.Width())
				}
			}
			v.selection.forward.Emit("clicked")
			return true
		}},
		uiStep{"choose recipients", func(u *ui) bool {
			d = forwardStateOf(u.c.Host()).dialog
			if d == nil || !d.loaded {
				return false
			}
			if len(d.batch) != 2 || d.footer.Visible() {
				failf("bad picker state")
			}
			return true
		}},
		sbStepPainted(8), stepShot(dir, "forward"),
		uiStep{"back from picker", func(u *ui) bool {
			d.close()
			v := u.chatView
			if len(v.selectedMessages()) != 2 {
				failf("cancelled picker cleared messages")
			}
			v.selection.forward.Emit("clicked")
			return true
		}},
		uiStep{"select two recipients", func(u *ui) bool {
			d = forwardStateOf(u.c.Host()).dialog
			if d == nil || !d.loaded {
				return false
			}
			for i, c := range d.shown {
				if c.ID == fake.M3DirectID {
					continue
				}
				if d.toggle(i) {
					targets = append(targets, c.ID)
				}
				if len(targets) == 2 {
					break
				}
			}
			if len(targets) != 2 || !d.footer.Visible() {
				failf("recipient count %d", len(targets))
			}
			return true
		}},
		sbStepPainted(8), stepShot(dir, "recipients"),
		uiStep{"send once", func(u *ui) bool { d.submit(); d.submit(); return true }},
		uiStep{"forwarded in order", func(u *ui) bool {
			if !d.closed {
				return false
			}
			if u.chatView.selection != nil || !u.chatView.input.root.Visible() {
				failf("selection survived forwarding")
			}
			for _, id := range targets {
				msgs, err := fb.FetchMessages(context.Background(), id, 2, nil)
				if err != nil || len(msgs) < 2 || msgs[len(msgs)-2].Text != want[0].Text || msgs[len(msgs)-1].Text != want[1].Text {
					failf("wrong forwarded messages in %s: %v", id, err)
				}
			}
			u.chatView.selectMessages(true)
			if !u.escape() || u.chatView.selection != nil {
				failf("Escape did not leave selection")
			}
			return true
		}},
	)...)
}

func TestShiftClickStartsMessageSelection(t *testing.T) {
	setupForward(t)
	registerStatus()
	registerChatInfo()
	fb := newM3(t)
	var rows []*timelineRow
	bubbleCenter := func(v *ChatView, w *timelineRow) (float64, float64, bool) {
		r, ok := rectIn(w.bubble, v.scroll)
		if !ok {
			return 0, 0, false
		}
		return float64(r.Min.X + r.Dx()/2), float64(r.Min.Y + r.Dy()/2), true
	}
	runUISteps(t, fb, Options{Width: 1200, Height: 850, Theme: "dark"}, steps(
		patient(stepLoaded, 3), stepOpen(fake.M3DirectID),
		uiStep{"pick two visible messages", func(u *ui) bool {
			v := u.chatView
			rows = nil
			for _, row := range v.rows {
				if w := v.bound[row.Key]; w != nil && w.msg != nil && selectableMessage(*w.msg) && rowOnScreen(v, w) {
					rows = append(rows, w)
				}
			}
			return len(rows) >= 3
		}},
		uiStep{"plain click on bubble does not select", func(u *ui) bool {
			v := u.chatView
			x, y, ok := bubbleCenter(v, rows[0])
			if !ok {
				failf("no bubble bounds")
				return true
			}
			v.beginSelectionDragAt(x, y, 0)
			v.endSelectionDrag()
			if v.selection != nil {
				failf("plain click on bubble started selection")
			}
			return true
		}},
		uiStep{"shift+click starts selection", func(u *ui) bool {
			v := u.chatView
			first := rows[0]
			x, y, ok := bubbleCenter(v, first)
			if !ok {
				failf("no bubble bounds")
				return true
			}
			v.beginSelectionDragAt(x, y, gdk.ShiftMask)
			v.endSelectionDrag()
			if v.selection == nil {
				failf("shift+click did not start selection")
				return true
			}
			if v.selection.anchor != first.msg.ID || len(v.selectedMessages()) != 1 || v.selectedMessages()[0].ID != first.msg.ID {
				failf("anchor=%q selected=%d", v.selection.anchor, len(v.selectedMessages()))
			}
			return true
		}},
		uiStep{"second shift+click extends range", func(u *ui) bool {
			v := u.chatView
			last := rows[len(rows)-1]
			x, y, ok := bubbleCenter(v, last)
			if !ok {
				failf("no bubble bounds")
				return true
			}
			v.beginSelectionDragAt(x, y, gdk.ShiftMask)
			v.endSelectionDrag()
			got := v.selectedMessages()
			if len(got) < 3 {
				failf("shift+click range selected %d messages, want >= 3", len(got))
			}
			return true
		}},
	)...)
}
