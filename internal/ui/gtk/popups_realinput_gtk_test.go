// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// Menus driven with real pointer and key events through Hyprland
// (hyprctl): what the simulated tests cannot show is which press GTK
// and the app really see when a menu opens.
//
// The events move the compositor's pointer and keyboard focus, so the
// tests run only when asked for, and only in a nested, hidden compositor:
// W4L_REAL_KEYS=1 W4L_REAL_POINTER=1 with HYPRLAND_INSTANCE_SIGNATURE of
// that compositor.

// realInput skips t unless it may send real pointer and key events.
func realInput(t *testing.T) {
	t.Helper()
	if os.Getenv("W4L_REAL_KEYS") != "1" || os.Getenv("W4L_REAL_POINTER") != "1" {
		t.Skip("set W4L_REAL_KEYS=1 and W4L_REAL_POINTER=1 (in a nested compositor) to send real keys and move the pointer through Hyprland")
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		t.Skip("not on Hyprland")
	}
	if _, err := exec.LookPath("hyprctl"); err != nil {
		t.Skip("no hyprctl")
	}
}

// hyprWindowAt is where the window of class is on the screen.
func hyprWindowAt(ctx context.Context, class string) (image.Point, bool) {
	out, err := exec.CommandContext(ctx, "hyprctl", "clients", "-j").Output()
	if err != nil {
		return image.Point{}, false
	}
	var clients []struct {
		Class string `json:"class"`
		At    []int  `json:"at"`
	}
	if json.Unmarshal(out, &clients) != nil {
		return image.Point{}, false
	}
	for _, c := range clients {
		if c.Class == class && len(c.At) == 2 {
			return image.Pt(c.At[0], c.At[1]), true
		}
	}
	return image.Point{}, false
}

// hyprClick moves the pointer to p (screen coordinates) and clicks the
// mouse button there (272 left, 273 right) in the window of class. It
// does not wait: the test waits for the effect.
func hyprClick(ctx context.Context, class string, p image.Point, button int) {
	hyprClickMods(ctx, class, "", p, button)
}

// hyprClickMods is hyprClick with mods ("SHIFT", "CTRL") held.
func hyprClickMods(ctx context.Context, class, mods string, p image.Point, button int) {
	go func() {
		for _, arg := range []string{
			fmt.Sprintf("hl.dsp.cursor.move({ x = %d, y = %d })", p.X-1, p.Y),
			fmt.Sprintf("hl.dsp.cursor.move({ x = %d, y = %d })", p.X, p.Y),
			fmt.Sprintf("hl.dsp.send_shortcut({ mods = '%s', key = 'mouse:%d', window = 'class:%s' })", mods, button, class),
			// The release reaches the window with the next motion.
			fmt.Sprintf("hl.dsp.cursor.move({ x = %d, y = %d })", p.X+1, p.Y),
		} {
			exec.CommandContext(ctx, "hyprctl", "dispatch", arg).Run()
			time.Sleep(60 * time.Millisecond)
		}
	}()
}

// After Tab, Escape or typing GTK shows the keyboard focus for good. A
// menu opened with the pointer must still open without a highlighted
// row, whichever menu and however often; arrow keys inside it and a menu
// opened from the keyboard show the highlight.
func TestRealInputMenuHighlight(t *testing.T) {
	realInput(t)
	t.Setenv("W4L_TEST_WINDOW", "1280x800")
	t.Cleanup(func() { pointerInput = false })
	ctx := t.Context()
	bad := &popProblems{}
	defer bad.report(t)
	var class string
	var origin image.Point // the window on the screen
	var menu *gtk.Popover
	var since time.Time
	at := func(u *ui, w gtk.Widgetter, dx, dy int) image.Point {
		r, _ := popBoundsIn(w, u.window)
		return origin.Add(image.Pt(r.Min.X+dx, r.Min.Y+dy))
	}
	center := func(u *ui, w gtk.Widgetter) image.Point {
		r, _ := popBoundsIn(w, u.window)
		return origin.Add(image.Pt((r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2))
	}
	key := func(name, k string) uiStep {
		return uiStep{name, func(u *ui) bool { hyprKey(ctx, class, k); since = time.Now(); return true }}
	}
	// opens waits for the menu that act opens with real input and
	// checks its focused row: no highlight after the pointer, one after
	// a key.
	opens := func(name string, byPointer bool, act func(u *ui), which func(u *ui) *gtk.Popover) []uiStep {
		tries := 0
		return []uiStep{
			{name + ": act", func(u *ui) bool { menu, tries = nil, 0; act(u); since = time.Now(); return true }},
			{name + ": menu open", func(u *ui) bool {
				menu = which(u)
				if menu == nil || !menu.Mapped() {
					// The compositor drops the first click after a popup
					// closed under a pointer it only warped: once more.
					if time.Since(since) > 1500*time.Millisecond && tries < 3 {
						tries++
						act(u)
						since = time.Now()
					}
					return false
				}
				f := u.window.Focus()
				return f != nil && gtk.BaseWidget(f).IsAncestor(menu) && time.Since(since) > 500*time.Millisecond
			}},
			{name + ": check", func(u *ui) bool {
				if pointerInput != byPointer {
					bad.addf("%s: the app took the last press for the pointer: %v, want %v", name, pointerInput, byPointer)
				}
				row := menuFocusRow(menu)
				if row == nil {
					bad.addf("%s: no row has the focus", name)
					return true
				}
				if shown := row.StateFlags()&gtk.StateFlagFocusVisible != 0; shown != !byPointer || u.window.FocusVisible() != !byPointer {
					bad.addf("%s: focused row shows the focus: %v, window: %v; want %v for both", name, shown, u.window.FocusVisible(), !byPointer)
				}
				return popSave(t, &u.window.Window, menu, "real-"+name)
			}},
		}
	}
	closed := func(name string) []uiStep {
		return []uiStep{
			key(name+": Escape", "Escape"),
			{name + ": closed", func(u *ui) bool { return menu == nil || !menu.IsVisible() }},
		}
	}
	groupRow := func(u *ui) *chatRow {
		for _, r := range u.sidebar.rows {
			if r.id == fake.M5GroupID && gtk.BaseWidget(r.root).Mapped() {
				return r
			}
		}
		return nil
	}
	chatRowMenu := func(u *ui) *gtk.Popover { return &u.sidebar.menu.popover.Popover }
	rightClickChatRow := func(u *ui) { hyprClick(ctx, class, at(u, groupRow(u).root, 90, 30), 273) }
	sidebarMenu := func(u *ui) *gtk.Popover { return u.sidebar.headerMenu.Popover() }
	textMenu := func(u *ui) *gtk.Popover {
		return popFind(u.sidebar.search, func(p *gtk.Popover) bool { return p.HasCSSClass("menu") })
	}
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		stepOpenSlow(fake.GroupChatID),
		uiStep{"where the window is", func(u *ui) bool {
			class = u.app.ApplicationID()
			var ok bool
			origin, ok = hyprWindowAt(ctx, class)
			return ok && groupRow(u) != nil
		}},
		key("Tab", "Tab"),
		uiStep{"the window shows the keyboard focus", func(u *ui) bool { return u.window.FocusVisible() }},
		opens("chat-row-after-tab", true, rightClickChatRow, chatRowMenu),
		// An arrow key inside the pointer-opened menu: the highlight
		// shows, and the app knows the last press was a key although
		// the key never passed through the window.
		key("Down in the menu", "Down"),
		uiStep{"the menu shows the keyboard focus", func(u *ui) bool {
			row := menuFocusRow(menu)
			if row == nil || row.StateFlags()&gtk.StateFlagFocusVisible == 0 || pointerInput {
				if time.Since(since) > 3*time.Second {
					return failNow("after Down in the menu: focused row %v, pointerInput %v", row != nil, pointerInput)
				}
				return false
			}
			return true
		}},
		closed("chat row menu"),
		opens("chat-row-after-escape", true, rightClickChatRow, chatRowMenu),
		closed("chat row menu again"),
		opens("sidebar-menu-first-open", true, func(u *ui) {
			hyprClick(ctx, class, center(u, u.sidebar.headerMenu), 272)
		}, sidebarMenu),
		closed("sidebar menu"),
		uiStep{"click into the search field", func(u *ui) bool {
			hyprClick(ctx, class, center(u, u.sidebar.search), 272)
			return true
		}},
		uiStep{"search field focused", func(u *ui) bool { return sameObject(u.window.Focus(), u.sidebar.search) }},
		key("type", "a"),
		uiStep{"typed", func(u *ui) bool { return u.sidebar.search.Text() == "a" }},
		opens("text-field-after-typing", true, func(u *ui) {
			hyprClick(ctx, class, at(u, u.sidebar.search, 60, 8), 273)
		}, textMenu),
		closed("text field menu"),
		// From the keyboard: Space on the menu button.
		uiStep{"focus the menu button", func(u *ui) bool {
			u.sidebar.search.SetText("")
			u.sidebar.headerMenu.GrabFocus()
			return true
		}},
		opens("sidebar-menu-by-space", false, func(u *ui) { hyprKey(ctx, class, "space") }, sidebarMenu),
		closed("sidebar menu by key"),
	)...)
}

// A menu opened with a click on a button (the message chevron, the
// attach button, the chat header's ⋮) showed its last row hovered until
// the pointer moved: "Delete" looked armed with the pointer resting on
// the chevron. When a popover takes the grab GDK tells its surface that
// the pointer entered it, and GTK looked for the widget under the
// pointer before the popover had its first layout: all rows still sat on
// one spot, and the search goes through them last to first.
func TestRealPointerButtonMenusOpenWithoutHover(t *testing.T) {
	realInput(t)
	t.Setenv("W4L_TEST_WINDOW", "1280x800")
	ctx := t.Context()
	bad := &popProblems{}
	defer bad.report(t)
	var class string
	var origin image.Point
	var row *timelineRow
	var menu *gtk.Popover
	var since time.Time
	center := func(u *ui, w gtk.Widgetter) image.Point {
		r, _ := popBoundsIn(w, u.window)
		return origin.Add(image.Pt((r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2))
	}
	// clicked clicks button with the real pointer and checks the menu
	// that opens: the pointer rests on the button, so no row is hovered.
	clicked := func(name string, button func(u *ui) gtk.Widgetter, which func(u *ui) *gtk.Popover) []uiStep {
		tries := 0
		return []uiStep{
			{name + ": click", func(u *ui) bool {
				menu, tries = nil, 0
				hyprClick(ctx, class, center(u, button(u)), 272)
				since = time.Now()
				return true
			}},
			{name + ": menu open", func(u *ui) bool {
				menu = which(u)
				if menu == nil || !menu.Mapped() {
					if time.Since(since) > 1500*time.Millisecond && tries < 3 {
						tries++
						hyprClick(ctx, class, center(u, button(u)), 272)
						since = time.Now()
					}
					return false
				}
				return time.Since(since) > 600*time.Millisecond
			}},
			{name + ": check", func(u *ui) bool {
				rows := menuRows(menu)
				if len(rows) < 2 {
					bad.addf("%s: %d rows", name, len(rows))
				}
				for i, r := range rows {
					if gtk.BaseWidget(r).StateFlags()&gtk.StateFlagPrelight != 0 {
						bad.addf("%s: row %d of %d is hovered with the pointer on the button", name, i+1, len(rows))
					}
				}
				if !popContents(menu).CanTarget() {
					bad.addf("%s: the open menu cannot be clicked", name)
				}
				return popSave(t, &u.window.Window, menu, "real-"+name)
			}},
			{name + ": Escape", func(u *ui) bool { hyprKey(ctx, class, "Escape"); return true }},
			{name + ": closed", func(u *ui) bool { return !menu.IsVisible() }},
		}
	}
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		stepOpenSlow(fake.GroupChatID),
		uiStep{"where the window is", func(u *ui) bool {
			class = u.app.ApplicationID()
			var ok bool
			origin, ok = hyprWindowAt(ctx, class)
			row = onScreenRow(u, false)
			return ok && row != nil && row.menu.chevron.Width() > 0
		}},
		clicked("chevron-menu", func(u *ui) gtk.Widgetter { return row.menu.chevron },
			func(u *ui) *gtk.Popover { return row.menu.popover }),
		// The same message again: its menu is built anew each time.
		clicked("chevron-menu-again", func(u *ui) gtk.Widgetter { return row.menu.chevron },
			func(u *ui) *gtk.Popover { return row.menu.popover }),
		clicked("attach-menu", func(u *ui) gtk.Widgetter { return u.chatView.input.attach },
			func(u *ui) *gtk.Popover { return u.chatView.input.attach.Popover() }),
		clicked("chat-header-menu", func(u *ui) gtk.Widgetter {
			for _, e := range u.chatView.header {
				if e.id == headerInfo {
					return e.widget
				}
			}
			return nil
		}, func(u *ui) *gtk.Popover { return u.chatView.headerMenu }),
	)...)
}
