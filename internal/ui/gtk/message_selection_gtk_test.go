//go:build !race

package gtkui

import (
	"context"
	"os"
	"testing"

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
