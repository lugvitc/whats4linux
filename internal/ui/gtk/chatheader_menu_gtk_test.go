//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

func TestChatWindowRightClickOpensHeaderMenu(t *testing.T) {
	setupChatInfo(t)
	var popped []*gtk.Popover
	prev := popupPopover
	popupPopover = func(p *gtk.Popover) { popped = append(popped, p) }
	t.Cleanup(func() { popupPopover = prev })

	runUISteps(t, newM5(t), Options{Width: 1200, Height: 850}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5ContactID),
		uiStep{"right click on bubble does not open header menu", func(u *ui) bool {
			v := u.chatView
			var row *timelineRow
			for _, w := range v.bound {
				if w.msg != nil && w.bubble.Mapped() && rowOnScreen(v, w) {
					row = w
					break
				}
			}
			if row == nil {
				return false
			}
			r, ok := rectIn(row.bubble, v.rootBox)
			if !ok {
				return false
			}
			popped = nil
			v.headerRight.Emit("pressed", 1, float64(r.Min.X+r.Dx()/2), float64(r.Min.Y+r.Dy()/2))
			if len(popped) != 0 {
				failf("right click inside bubble opened %d header popovers", len(popped))
			}
			return true
		}},
		uiStep{"right click on header opens header menu", func(u *ui) bool {
			v := u.chatView
			r, ok := rectIn(v.name, v.rootBox)
			if !ok {
				failf("no header title bounds")
				return true
			}
			popped = nil
			v.headerRight.Emit("pressed", 1, float64(r.Min.X+10), float64(r.Min.Y+r.Dy()/2))
			if len(popped) != 1 || !samePopover(popped[0], v.headerMenu) {
				failf("right click on header opened %d popovers", len(popped))
				return true
			}
			chat, _ := u.c.Host().OpenChat()
			var want []string
			for _, item := range chatHeaderMenuItems(u.c.Host(), chat) {
				want = append(want, item.label)
			}
			if got := buttonLabels(v.headerMenu.Child()); !slices.Equal(got, want) || len(got) == 0 {
				failf("header menu items %q, want %q", got, want)
			}
			pt, ok := v.headerMenu.PointingTo()
			if !ok || v.headerMenu.HAlign() != gtk.AlignStart || pt.Width() != 1 {
				failf("right-click menu was not positioned at pointer (ok=%v align=%v)", ok, v.headerMenu.HAlign())
			}
			return true
		}},
		uiStep{"right click on timeline background opens header menu", func(u *ui) bool {
			v := u.chatView
			var row *timelineRow
			for _, w := range v.bound {
				if w.msg != nil && w.bubble.Mapped() && rowOnScreen(v, w) {
					row = w
					break
				}
			}
			if row == nil {
				return false
			}
			rowR, ok1 := rectIn(row.root, v.rootBox)
			bubR, ok2 := rectIn(row.bubble, v.rootBox)
			if !ok1 || !ok2 {
				return false
			}
			// Pick empty row space beside the bubble.
			x := float64(rowR.Min.X + 8)
			if bubR.Min.X-rowR.Min.X < 20 {
				x = float64(rowR.Max.X - 8)
			}
			y := float64(bubR.Min.Y + bubR.Dy()/2)
			popped = nil
			v.headerRight.Emit("pressed", 1, x, y)
			if len(popped) != 1 || !samePopover(popped[0], v.headerMenu) {
				failf("right click beside bubble opened %d popovers", len(popped))
			}
			return true
		}},
		uiStep{"right click on composer pill opens header menu", func(u *ui) bool {
			v := u.chatView
			r, ok := rectIn(v.input.root, v.rootBox)
			if !ok {
				failf("no composer bounds")
				return true
			}
			popped = nil
			v.headerRight.Emit("pressed", 1, float64(r.Min.X+4), float64(r.Min.Y+r.Dy()/2))
			if len(popped) != 1 || !samePopover(popped[0], v.headerMenu) {
				failf("right click on composer outer edge opened %d popovers", len(popped))
			}
			return true
		}},
		uiStep{"three-dots button still anchors to button", func(u *ui) bool {
			v := u.chatView
			popped = nil
			for _, e := range v.header {
				if e.id == headerInfo {
					e.widget.(*gtk.Button).Emit("clicked")
					break
				}
			}
			if len(popped) != 1 || !samePopover(popped[0], v.headerMenu) {
				failf("three dots click opened %d popovers", len(popped))
				return true
			}
			if _, ok := v.headerMenu.PointingTo(); ok || v.headerMenu.HAlign() != gtk.AlignEnd {
				failf("three dots menu kept pointer override (pointingTo=%v align=%v)", ok, v.headerMenu.HAlign())
			}
			return true
		}},
		uiStep{"no secondary-click blocker on list or scroll", func(u *ui) bool {
			for _, w := range []gtk.Widgetter{u.chatView.list, u.chatView.scroll} {
				ctrls := gtk.BaseWidget(w).ObserveControllers()
				for i := uint(0); i < ctrls.NItems(); i++ {
					if g, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok {
						btn := g.Button()
						if btn == 0 || btn == gdk.BUTTON_SECONDARY {
							failf("controller on %s claims button %d", gtk.BaseWidget(w).CSSName(), btn)
						}
					}
				}
			}
			return true
		}},
	)...)
}
