// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// sbChatRow is the bound chat-list row of chatID that is inside the
// visible part of the list (nil: none).
func sbChatRow(u *ui, chatID string) *chatRow {
	for _, r := range u.sidebar.inbox.rows {
		if r.id == chatID && r.root.Mapped() && sbInside(u, r.root, u.sidebar.view.Parent()) {
			return r
		}
	}
	return nil
}

// TestSidebarAndChatContrast measures, from the pixels the window paints
// in both themes, the texts and icons that were hard to read in the light
// theme: the unread badge and the rail badge (white on the dark theme's
// bright green, 2.4:1), the green time of an unread chat (3.6:1), the
// time and preview of the selected row (3.9:1), the welcome text (4.0:1)
// and the search placeholder (4.3:1). Body-size text needs 4.5:1, icons
// 3:1.
func TestSidebarAndChatContrast(t *testing.T) {
	testUI(t)
	sbCrispText(t)
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		r := &sbReadings{dir: dir, run: theme}
		// The light theme's badges are white on green (3:1).
		badge := 4.5
		if theme == "light" {
			badge = 3
		}
		var read, unread string // a read chat and one with an unread count, both in view
		callTime := func(u *ui) *gtk.Widget {
			list := sbFirst(u.sidebar.Root, sbWithClass("calls-list"))
			return sbFirst(list, func(w *gtk.Widget) bool { return w.HasCSSClass("chat-time") && sbInside(u, w, list.Parent()) })
		}
		runUISteps(t, newM5WithCalls(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3), stepSelf, sbStepNoPointer,
			uiStep{"an unread and a read chat in view", func(u *ui) bool {
				read, unread = "", ""
				for i, c := range u.sidebar.list.shown {
					chat, ok := u.sidebar.list.chat(c)
					if !ok || chat.ParentJID != "" || chat.ID == fake.M5GroupID {
						continue
					}
					if chat.Unread > 0 && unread == "" {
						if unread = chat.ID; sbChatRow(u, unread) == nil {
							u.sidebar.view.ScrollTo(uint(i), gtk.ListScrollNone, nil) // a short window
							return false
						}
					}
					if chat.Unread == 0 && read == "" && !chat.LastAt.IsZero() && sbChatRow(u, chat.ID) != nil {
						read = chat.ID
					}
				}
				return read != "" && unread != ""
			}},
			sbStepPainted(3),
			uiStep{"nothing open", func(u *ui) bool {
				a, b := sbChatRow(u, read), sbChatRow(u, unread)
				if a == nil || b == nil || !r.shoot(u) {
					return false
				}
				side := u.sidebar.Root
				r.read(u, "chat list: time", a.time, 4.5, false, 0)
				r.read(u, "chat list: preview", a.preview, 4.5, false, 80)
				r.read(u, "chat list: name", a.name, 4.5, false, 60)
				r.read(u, "chat list: time of an unread chat", b.time, 4.5, false, 0)
				r.read(u, "chat list: unread badge", b.badge, badge, true, 0)
				r.read(u, "rail: unread badge", sbFirst(side, sbWithClass("rail-badge")), badge, true, 0)
				r.read(u, "search: placeholder", sbLabel(side, "Search or start a new chat"), 4.5, false, 0)
				r.read(u, "search: icon", sbFirst(side, sbWithClass("search-icon")), 3, false, 0)
				r.read(u, "welcome: text", sbFirst(u.content, sbWithClass("welcome-text")), 4.5, false, 0)
				r.read(u, "welcome: title", sbFirst(u.content, sbWithClass("welcome-title")), 3, false, 0)
				return r.settled()
			}},
			stepOpenSlow(fake.M5GroupID),
			sbStepPainted(3),
			uiStep{"group open", func(u *ui) bool {
				row := sbChatRow(u, fake.M5GroupID) // Select scrolled to it
				if row == nil || !row.root.HasCSSClass("selected") || !r.shoot(u) {
					return false
				}
				r.read(u, "selected row: time", row.time, 4.5, false, 0)
				r.read(u, "selected row: preview", row.preview, 4.5, false, 60)
				r.read(u, "selected row: name", row.name, 4.5, false, 60)
				return r.settled()
			}},
			stepTab(callsTabID),
			uiStep{"calls listed", func(u *ui) bool { c := visibleCalls(u.c.host()); return c != nil && len(c.recent) > 0 }},
			sbStepPainted(3),
			uiStep{"calls", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				r.read(u, "calls: Add favourite", sbLabel(u.sidebar.Root, "Add favourite"), 4.5, false, 0)
				return r.settled()
			}},
			uiStep{"a call's time in view", func(u *ui) bool {
				if callTime(u) != nil {
					return true
				}
				list := sbFirst(u.sidebar.Root, sbWithClass("calls-list")) // a short window: scroll to the last call
				list.Cast().(*gtk.ListView).ScrollTo(visibleCalls(u.c.host()).list.NItems()-1, gtk.ListScrollNone, nil)
				return false
			}},
			sbStepPainted(3),
			uiStep{"call time", func(u *ui) bool {
				tm := callTime(u)
				if tm == nil || !r.shoot(u) {
					return false
				}
				r.read(u, "calls: time", tm, 4.5, false, 0)
				return r.settled()
			}},
		)...)
		r.report(t)
	}
}

// TestAddFavouriteLooksDisabled: "Add favourite" in the Calls tab is
// switched off when the backend keeps no call log. It then looks switched
// off in both themes (not the colour of the names under it) and is still
// readable: the stock grey it used to get was 3.0:1 on white.
func TestAddFavouriteLooksDisabled(t *testing.T) {
	testUI(t)
	sbCrispText(t)
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		// With a call log the row is on, without one it is off.
		read := func(run string, b model.Backend, on bool) sbReading {
			r := &sbReadings{dir: dir, run: theme + ", " + run}
			runUISteps(t, b, Options{Theme: theme}, steps(
				patient(stepLoaded, 3), stepSelf, sbStepNoPointer,
				stepTab(callsTabID),
				uiStep{"Add favourite shown", func(u *ui) bool {
					l := sbLabel(u.sidebar.Root, "Add favourite")
					if l == nil {
						return false
					}
					if l.IsSensitive() != on {
						failf("%s: Add favourite sensitive = %v", r.run, l.IsSensitive())
					}
					return true
				}},
				sbStepPainted(3),
				uiStep{"measure", func(u *ui) bool {
					if !r.shoot(u) {
						return false
					}
					r.read(u, "calls: Add favourite", sbLabel(u.sidebar.Root, "Add favourite"), 4.5, false, 0)
					return r.settled()
				}},
			)...)
			r.report(t)
			if len(r.list) != 1 {
				t.Fatalf("%s: %d readings", r.run, len(r.list))
			}
			return r.list[0]
		}
		on := read("with a call log", newM5WithCalls(t), true)
		off := read("without a call log", newM5(t), false)
		if off.fg == on.fg || off.bg != on.bg {
			t.Errorf("%s: switched off, Add favourite is %s on %s; switched on %s on %s: it does not look switched off",
				theme, sbHex(off.fg), sbHex(off.bg), sbHex(on.fg), sbHex(on.bg))
		}
		if sbContrast(off.fg, off.bg) >= sbContrast(on.fg, on.bg) {
			t.Errorf("%s: switched off, Add favourite stands out more (%s) than switched on (%s)", theme, sbHex(off.fg), sbHex(on.fg))
		}
	}
}

// TestPollViewVotesContrast: "View votes" under a poll nobody voted in
// is switched off, but still text to read: it was the secondary colour at
// 65 % opacity (2.7:1 on the dark theme's sent bubble).
func TestPollViewVotesContrast(t *testing.T) {
	testUI(t)
	sbCrispText(t)
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		r := &sbReadings{dir: dir, run: theme}
		// The switched-off button, once it is inside the visible part of
		// the timeline (a short window shows the top of its card first:
		// the timeline is scrolled on until the button is in view).
		off := func(u *ui) *gtk.Widget {
			view, ok := sbRectIn(u.chatView.scroll, u.window)
			b := sbFirst(u.chatView.Root, func(w *gtk.Widget) bool { return w.HasCSSClass("poll-view-votes") && !w.Sensitive() })
			if !ok || b == nil {
				return nil
			}
			r, laid := sbRectIn(b, u.window)
			if !laid {
				return nil
			}
			if below := r.bottom() - view.bottom(); below > 0 {
				u.chatView.adj.SetValue(u.chatView.adj.Value() + float64(below+8))
				return nil
			}
			if r.y < view.y {
				return nil
			}
			return b
		}
		jumped := false
		runUISteps(t, fb, Options{Theme: theme}, steps(
			patient(stepLoaded, 3), sbStepNoPointer,
			stepOpenSlow(fake.M6GroupID),
			uiStep{"jump to the poll", func(u *ui) bool {
				u.c.Host().JumpToMessage(fake.M6GroupID, fake.M6MsgPollNoVotes, func(found bool) { jumped = found })
				return true
			}},
			// The jump highlights the row for a moment: measure after it.
			uiStep{"poll without votes shown", func(u *ui) bool { return jumped && off(u) != nil && u.chatView.Highlighted() == "" }},
			sbStepPainted(3),
			uiStep{"measure", func(u *ui) bool {
				if off(u) == nil || !r.shoot(u) {
					return false
				}
				b := off(u)
				if b == nil {
					return false
				}
				r.read(u, "poll without votes: View votes", sbFirst(b, sbOfType("GtkLabel")), 4.5, false, 0)
				return r.settled()
			}},
		)...)
		fb.Close()
		r.report(t)
	}
}

// TestCallsBannerContrast: the Calls tab's "Notifications are off" banner
// is readable in both themes. Its link was the dark theme's bright green
// on the light theme's pale green.
func TestCallsBannerContrast(t *testing.T) {
	testUI(t)
	sbCrispText(t)
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		r := &sbReadings{dir: dir, run: theme}
		runUISteps(t, newM5WithCalls(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3), stepSelf, sbStepNoPointer,
			uiStep{"notifications off", func(u *ui) bool {
				p := u.c.host().Prefs()
				p.CallNotifications = false
				u.c.host().ApplyPrefs(p)
				return true
			}},
			stepTab("calls"),
			sbStepPainted(3),
			uiStep{"banner", func(u *ui) bool {
				banner := sbFirst(u.sidebar.Root, sbWithClass("calls-banner"))
				if banner == nil || !banner.Mapped() || !r.shoot(u) {
					return false
				}
				r.read(u, "calls banner: text", sbLabel(banner, "Notifications are off."), 4.5, false, 0)
				r.read(u, "calls banner: Turn on", sbLabel(banner, "Turn on"), 4.5, false, 0)
				r.read(u, "calls banner: bell", sbFirst(banner, sbWithClass("calls-accent")), 3, true, 0)
				return r.settled()
			}},
		)...)
		r.report(t)
	}
}
