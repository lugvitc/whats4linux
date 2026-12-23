// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// onScreenRow is a row of the open chat whose bubble is fully visible
// and has the message menu; fromMe picks a sent or a received one.
func onScreenRow(u *ui, fromMe bool) *timelineRow {
	for _, w := range u.chatView.bound {
		if w.msg != nil && w.menu != nil && w.msg.FromMe == fromMe && w.root.Mapped() && rowOnScreen(u.chatView, w) {
			return w
		}
	}
	return nil
}

// The message menu opened from the chevron lay over its own bubble with
// "Reply" under the pointer; opened with a right click it was centred
// under the pointer and could hang over the sidebar, while the chat row
// menu starts at the pointer.
func TestMessageMenuPlacement(t *testing.T) {
	for _, size := range popWindowSizes {
		t.Run(size, func(t *testing.T) {
			t.Setenv("W4L_TEST_WINDOW", size)
			bad := &popProblems{}
			defer bad.report(t)
			var row *timelineRow
			var click image.Point // the right click, in window coordinates
			pick := func(fromMe bool) uiStep {
				return uiStep{fmt.Sprintf("a row, sent=%v", fromMe), func(u *ui) bool {
					row = onScreenRow(u, fromMe)
					return row != nil && row.menu.chevron.Width() > 0
				}}
			}
			area := func(u *ui) image.Rectangle {
				r, _ := popBoundsIn(u.chatView.Root, u.window)
				return r
			}
			fromChevron := func(name string) []uiStep {
				return popProbe(t, name+"-"+size, func(u *ui) *gtk.Popover {
					row.menu.open(nil)
					return row.menu.popover
				}, func(u *ui, p *gtk.Popover) {
					menu, _ := popWindowRect(&u.window.Window, p)
					bubble, _ := popBoundsIn(row.menu.bubble, u.window)
					chevron, _ := popBoundsIn(row.menu.chevron, u.window)
					want := menuByChevron(bubble, chevron, menu.Size(), area(u))
					if d := menu.Min.Sub(want); d.X < -1 || d.X > 1 || d.Y < -1 || d.Y > 1 {
						bad.addf("%s: menu at %v, want %v (bubble %v, chat area %v)", name, menu.Min, want, bubble, area(u))
					}
					if !menu.In(area(u)) {
						bad.addf("%s: menu %v leaves the chat area %v", name, menu, area(u))
					}
					if center := chevron.Min.Add(chevron.Size().Div(2)); center.In(menu) {
						bad.addf("%s: menu %v lies under the pointer on the chevron %v", name, menu, chevron)
					}
					// Where a side of the bubble has room (always in the
					// wide window) the menu covers none of the message
					// and touches the bubble next to the chevron.
					free := image.Rectangle{Min: want, Max: want.Add(menu.Size())}
					if size == popWindowSizes[0] && free.Overlaps(bubble) {
						bad.addf("%s: no side of the bubble %v has room in %v", name, bubble, area(u))
					}
					if !free.Overlaps(bubble) {
						if menu.Overlaps(bubble) {
							bad.addf("%s: menu %v covers its bubble %v", name, menu, bubble)
						}
						if !menu.Inset(-menuReach - menuGap).Overlaps(chevron) {
							bad.addf("%s: menu %v is out of reach of the chevron %v", name, menu, chevron)
						}
					}
				})
			}
			// rightClick opens the menu at (x, y) from the bubble's right
			// (far=true) or left edge and returns where the corner must be.
			rightClick := func(name string, far bool, check func(menu image.Rectangle) string) []uiStep {
				return popProbe(t, name+"-"+size, func(u *ui) *gtk.Popover {
					x := 6
					if far {
						x = row.menu.bubble.Width() - 6
					}
					click = popPointIn(u, row.menu.bubble, x, 6)
					r := gdk.NewRectangle(x, 6, 1, 1)
					row.menu.open(&r)
					return row.menu.popover
				}, func(u *ui, p *gtk.Popover) {
					menu, _ := popWindowRect(&u.window.Window, p)
					want := menuAtPointer(click, menu.Size(), area(u))
					if d := menu.Min.Sub(want); d.X < -1 || d.X > 1 || d.Y < -1 || d.Y > 1 {
						bad.addf("%s: menu at %v for a click at %v, want %v", name, menu.Min, click, want)
					}
					if !menu.In(area(u)) {
						bad.addf("%s: menu %v leaves the chat area %v", name, menu, area(u))
					}
					if msg := check(menu); msg != "" {
						bad.addf("%s: %s (menu %v, click %v)", name, msg, menu, click)
					}
				})
			}
			startsAtPointer := func(menu image.Rectangle) string {
				if d := menu.Min.X - click.X; d < -1 || d > 1 {
					return "the menu does not start at the pointer"
				}
				return ""
			}
			var chatRowClick image.Point
			runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
				stepLoaded,
				stepOpenSlow(fake.GroupChatID),
				pick(false),
				fromChevron("chevron-received"),
				// The bubble's left edge is next to the sidebar: a
				// centred menu reached over it.
				rightClick("rightclick-received", false, startsAtPointer),
				pick(true),
				fromChevron("chevron-sent"),
				// At the right edge of the chat area the menu ends at
				// the pointer instead.
				rightClick("rightclick-sent-right-edge", true, func(menu image.Rectangle) string {
					if menu.Min.X > click.X || menu.Max.X < click.X-1 {
						return "the menu is not at the pointer"
					}
					return ""
				}),
				// The reference: the chat row menu starts at the pointer.
				popProbe(t, "chat-row-"+size, func(u *ui) *gtk.Popover {
					for _, r := range u.sidebar.rows {
						if r.id == fake.GroupChatID {
							chatRowClick = popPointIn(u, r.root, 80, 24)
							u.sidebar.openMenuAt(r, 80, 24)
							return &u.sidebar.menu.popover.Popover
						}
					}
					return nil
				}, func(u *ui, p *gtk.Popover) {
					menu, _ := popWindowRect(&u.window.Window, p)
					if d := menu.Min.Sub(chatRowClick); d.X < -1 || d.X > 1 || d.Y < -1 || d.Y > 1 {
						bad.addf("chat row menu at %v for a click at %v", menu.Min, chatRowClick)
					}
				}),
			)...)
		})
	}
}
