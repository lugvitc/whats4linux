// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// sbChatRow is the bound chat-list row of chatID (nil: not on screen).
func sbChatRow(u *ui, chatID string) *chatRow {
	for _, r := range u.sidebar.inbox.rows {
		if r.id == chatID && r.root.Mapped() {
			return r
		}
	}
	return nil
}

// TestSidebarAndChatContrast measures, from the pixels the window paints
// in both themes, the texts and icons that were hard to read in the light
// theme: the unread badge and the rail badge (white on the green, 2.4:1),
// the green time of an unread chat (3.6:1), the time and preview of the
// selected row (3.9:1), the welcome text (4.0:1) and the search
// placeholder (4.3:1). Body-size text needs 4.5:1, icons 3:1.
func TestSidebarAndChatContrast(t *testing.T) {
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		r := &sbReadings{dir: dir, run: theme}
		var read, unread string // a read chat and one with an unread count
		runUISteps(t, newM5WithCalls(t), Options{Theme: theme}, steps(
			patient(stepLoaded, 3), stepSelf,
			uiStep{"rows bound", func(u *ui) bool {
				read, unread = "", ""
				for _, c := range u.sidebar.list.chats {
					row := sbChatRow(u, c.ID)
					if row == nil || c.ParentJID != "" {
						continue
					}
					if c.Unread > 0 && unread == "" && c.ID != fake.M5GroupID {
						unread = c.ID
					}
					if c.Unread == 0 && read == "" && !c.LastAt.IsZero() {
						read = c.ID
					}
				}
				return read != "" && unread != ""
			}},
			sbStepPainted(3),
			uiStep{"nothing open", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				side := u.sidebar.Root
				a, b := sbChatRow(u, read), sbChatRow(u, unread)
				r.read(u, "chat list: time", a.time, 4.5, false, 0)
				r.read(u, "chat list: preview", a.preview, 4.5, false, 80)
				r.read(u, "chat list: name", a.name, 4.5, false, 60)
				r.read(u, "chat list: time of an unread chat", b.time, 4.5, false, 0)
				r.read(u, "chat list: unread badge", b.badge, 4.5, true, 0)
				r.read(u, "rail: unread badge", sbFirst(side, sbWithClass("rail-badge")), 4.5, true, 0)
				r.read(u, "search: placeholder", sbLabel(side, "Search or start a new chat"), 4.5, false, 0)
				r.read(u, "search: icon", sbFirst(side, sbWithClass("search-icon")), 3, false, 0)
				r.read(u, "welcome: text", sbFirst(u.content, sbWithClass("welcome-text")), 4.5, false, 0)
				r.read(u, "welcome: title", sbFirst(u.content, sbWithClass("welcome-title")), 3, false, 0)
				return true
			}},
			stepOpenSlow(fake.M5GroupID),
			uiStep{"row selected", func(u *ui) bool { return sbChatRow(u, fake.M5GroupID) != nil }},
			sbStepPainted(3),
			uiStep{"group open", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				row := sbChatRow(u, fake.M5GroupID)
				if !row.root.HasCSSClass("selected") {
					return false
				}
				r.read(u, "selected row: time", row.time, 4.5, false, 0)
				r.read(u, "selected row: preview", row.preview, 4.5, false, 60)
				r.read(u, "selected row: name", row.name, 4.5, false, 60)
				return true
			}},
			stepTab(callsTabID),
			uiStep{"calls listed", func(u *ui) bool { c := visibleCalls(u.c.host()); return c != nil && len(c.recent) > 0 }},
			sbStepPainted(3),
			uiStep{"calls", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				side := u.sidebar.Root
				r.read(u, "calls: Add favourite", sbLabel(side, "Add favourite"), 4.5, false, 0)
				r.read(u, "calls: time", sbFirst(side, func(w *gtk.Widget) bool {
					return w.HasCSSClass("chat-time") && sbFirst(sbSide(u), sbWithClass("calls-row")) != nil
				}), 4.5, false, 0)
				return true
			}},
		)...)
		r.report(t)
	}
}

// TestPollViewVotesContrast: "View votes" under a poll nobody voted in
// is switched off, but still text to read: it was the secondary colour at
// 65 % opacity (2.7:1 on the dark theme's sent bubble).
func TestPollViewVotesContrast(t *testing.T) {
	dir := t.TempDir()
	for _, theme := range []string{"light", "dark"} {
		fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		r := &sbReadings{dir: dir, run: theme}
		off := func(u *ui) *gtk.Widget {
			return sbFirst(u.chatView.Root, func(w *gtk.Widget) bool { return w.HasCSSClass("poll-view-votes") && !w.Sensitive() })
		}
		runUISteps(t, fb, Options{Theme: theme}, steps(
			patient(stepLoaded, 3),
			stepOpenSlow(fake.M6GroupID),
			uiStep{"poll without votes shown", func(u *ui) bool { return off(u) != nil }},
			sbStepPainted(3),
			uiStep{"measure", func(u *ui) bool {
				if !r.shoot(u) {
					return false
				}
				b := off(u)
				r.read(u, "poll without votes: View votes", sbFirst(b, sbOfType("GtkLabel")), 4.5, false, 0)
				return true
			}},
		)...)
		fb.Close()
		r.report(t)
	}
}
