// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// rightClickOf is the right-click gesture of w (nil: none).
func rightClickOf(w gtk.Widgetter) *gtk.GestureClick {
	list := gtk.BaseWidget(w).ObserveControllers()
	for i := range list.NItems() {
		if g, ok := list.Item(i).Cast().(*gtk.GestureClick); ok && g.Button() == gdk.BUTTON_SECONDARY {
			return g
		}
	}
	return nil
}

// A right click in the chat opens the menu of the ⋮ button, at the pointer.
func TestChatRightClickMenu(t *testing.T) {
	setupChatInfo(t)
	registerMessageMenuCore()
	popped := stubPopups(t)
	// click right-clicks the point at of w and is that point in the window.
	click := func(u *ui, w gtk.Widgetter, at image.Point) image.Point {
		*popped = nil
		rightClickOf(w).Emit("pressed", 1, float64(at.X), float64(at.Y))
		return popPointIn(u, w, at.X, at.Y)
	}
	// corner is the top left corner of the menu p in the window.
	corner := func(u *ui, p *gtk.Popover) image.Point {
		r, _ := p.PointingTo()
		return popPointIn(u, p.Parent(), r.X(), r.Y()+r.Height())
	}
	near := func(a, b int) bool { return a-b <= 1 && b-a <= 1 } // whole pixels
	header := func(u *ui) gtk.Widgetter { return u.chatView.rootBox.FirstChild() }
	runUISteps(t, newM5(t), Options{Width: 1200, Height: 850}, steps(
		patient(stepLoaded, 3),
		uiStep{"no chat open", func(u *ui) bool {
			click(u, header(u), image.Pt(50, 20))
			if len(*popped) != 0 {
				failf("a menu without a chat")
			}
			return true
		}},
		stepOpenSlow(fake.M5ContactID),
		uiStep{"at the pointer", func(u *ui) bool {
			v := u.chatView
			for _, w := range []gtk.Widgetter{header(u), v.area} {
				at := click(u, w, image.Pt(220, 20))
				if len(*popped) != 1 || !samePopover((*popped)[0], v.headerMenu) {
					failf("right click at %v opened %d menus", at, len(*popped))
					return true
				}
				if got := corner(u, v.headerMenu); !near(got.X, at.X) || !near(got.Y, at.Y) || v.headerMenu.HAlign() != gtk.AlignStart {
					failf("right click at %v: menu at %v", at, got)
				}
			}
			chat, _ := u.c.Host().OpenChat()
			var want []string
			for _, item := range chatHeaderMenuItems(u.c.Host(), chat) {
				want = append(want, item.label)
			}
			if got := buttonLabels(v.headerMenu.Child()); len(got) == 0 || !slices.Equal(got, want) {
				failf("entries %q, want %q", got, want)
			}
			return true
		}},
		uiStep{"inside the chat in its last corner", func(u *ui) bool {
			v := u.chatView
			area := gtk.BaseWidget(v.area)
			click(u, v.area, image.Pt(area.Width()-2, area.Height()-2))
			at := corner(u, v.headerMenu)
			chat, ok := popBoundsIn(v.rootBox, u.window)
			if menu := (image.Rectangle{Min: at, Max: at.Add(popoverSize(v.headerMenu))}); !ok || !menu.In(chat) {
				failf("menu %v outside of the chat %v", menu, chat)
			}
			return true
		}},
		uiStep{"not while selecting messages", func(u *ui) bool {
			u.chatView.selectMessages(true)
			click(u, u.chatView.area, image.Pt(220, 20))
			if u.chatView.selection == nil || len(*popped) != 0 {
				failf("selecting: a right click opened %d menus", len(*popped))
			}
			u.chatView.selectMessages(false)
			return true
		}},
		uiStep{"the button still has it below", func(u *ui) bool {
			v := u.chatView
			*popped = nil
			gtk.BaseWidget(v.headerMenu.Parent()).Cast().(*gtk.Button).Emit("clicked")
			if _, at := v.headerMenu.PointingTo(); len(*popped) != 1 || at || v.headerMenu.HAlign() != gtk.AlignEnd {
				failf("⋮ opened %d menus, at the pointer: %v", len(*popped), at)
			}
			return true
		}},
		uiStep{"messages keep theirs", func(u *ui) bool {
			w := onScreenRow(u, false)
			if w == nil || w.bubble.Width() == 0 {
				return false
			}
			around := w.menu.right.Widget()
			for _, part := range []gtk.Widgetter{w.text, w.menu.chevron} {
				if !gtk.BaseWidget(part).IsAncestor(around) {
					failf("a right click on %s does not come to the message", gtk.BaseWidget(part).CSSName())
				}
			}
			at := click(u, around, image.Pt(12, 10))
			// It hangs from the pointer, or ends there.
			if got := corner(u, w.menu.popover); !near(got.X, at.X) || !near(got.Y, at.Y) && !near(got.Y+popoverSize(w.menu.popover).Y, at.Y) {
				failf("message menu at %v for a right click at %v", got, at)
			}
			return true
		}},
	)...)
}

// Real clicks on a message and beside it: the message menu, the chat's
// menu, and Shift, which stays with the text (GTK extends the selected
// text); only Ctrl starts selecting messages.
func TestRealPointerChatClicks(t *testing.T) {
	realInput(t)
	t.Setenv("W4L_TEST_WINDOW", "1280x800")
	ctx := t.Context()
	var class string
	var origin image.Point
	var row *timelineRow
	// try clicks until it has the effect: the compositor drops the first
	// click after a popup closed under a pointer it only warped.
	try := func(name string, click func(u *ui), done func(u *ui) bool) uiStep {
		var since time.Time
		tries := 0
		return uiStep{name, func(u *ui) bool {
			if !done(u) {
				if tries < 4 && time.Since(since) > 1500*time.Millisecond {
					tries++
					since = time.Now()
					click(u)
				}
				return false
			}
			return time.Since(since) > 500*time.Millisecond
		}}
	}
	at := func(u *ui, w gtk.Widgetter, dx int) image.Point { // dx < 0: from the right edge
		r, _ := popBoundsIn(w, u.window)
		x := r.Min.X + dx
		if dx < 0 {
			x = r.Max.X + dx
		}
		return origin.Add(image.Pt(x, (r.Min.Y+r.Max.Y)/2))
	}
	open := func(p *gtk.Popover) bool { return p != nil && p.Mapped() }
	textMenu := func(u *ui) *gtk.Popover {
		return popFind(u.chatView.input.view, func(p *gtk.Popover) bool { return p.HasCSSClass("menu") })
	}
	onlyMessage := func(u *ui) bool {
		if open(u.chatView.headerMenu) {
			failf("a right click on a message opened the chat's menu")
		}
		return open(row.menu.popover)
	}
	escape := uiStep{"Escape", func(u *ui) bool {
		if open(row.menu.popover) || open(u.chatView.headerMenu) || open(textMenu(u)) {
			hyprKey(ctx, class, "Escape")
			time.Sleep(50 * time.Millisecond)
			return false
		}
		return true
	}}
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		stepOpenSlow(fake.GroupChatID),
		uiStep{"a message with some text", func(u *ui) bool {
			class = u.app.ApplicationID()
			var ok bool
			origin, ok = hyprWindowAt(ctx, class)
			for _, r := range u.chatView.rows {
				if w := u.chatView.bound[r.Key]; w != nil && w.msg != nil && !w.msg.FromMe && len(w.msg.Entities) == 0 && w.root.Mapped() && rowOnScreen(u.chatView, w) && w.text.Width() > 120 {
					row = w
				}
			}
			return ok && row != nil
		}},
		try("click into the text", func(u *ui) { hyprClick(ctx, class, at(u, row.text, 4), 272) },
			func(u *ui) bool { return sameObject(u.window.Focus(), row.text) }),
		uiStep{"mark the first letters", func(*ui) bool { row.text.SelectRegion(0, 3); return true }},
		try("Shift+click extends the marked text", func(u *ui) { hyprClickMods(ctx, class, "SHIFT", at(u, row.text, 90), 272) },
			func(u *ui) bool {
				if u.chatView.selection != nil {
					failf("Shift+click on a text selects messages")
					return true
				}
				start, end, ok := row.text.SelectionBounds()
				return ok && start == 0 && end > 4
			}),
		try("right click on the text", func(u *ui) { hyprClick(ctx, class, at(u, row.text, 40), 273) }, onlyMessage), escape,
		try("right click on the chevron", func(u *ui) { hyprClick(ctx, class, at(u, row.menu.chevron, 10), 273) }, onlyMessage), escape,
		try("right click beside the message", func(u *ui) { hyprClick(ctx, class, at(u, row.row, -20), 273) },
			func(u *ui) bool { return open(u.chatView.headerMenu) && !open(row.menu.popover) }), escape,
		try("right click in the text box", func(u *ui) { hyprClick(ctx, class, at(u, u.chatView.input.view, 40), 273) },
			func(u *ui) bool { return open(textMenu(u)) && !open(u.chatView.headerMenu) }), escape,
		try("Ctrl+click selects the message", func(u *ui) { hyprClickMods(ctx, class, "CTRL", at(u, row.text, 40), 272) },
			func(u *ui) bool { return len(u.chatView.selectedMessages()) == 1 }),
	)...)
}
