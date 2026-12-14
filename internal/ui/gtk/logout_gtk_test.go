// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

func TestHeaderMenuModel(t *testing.T) {
	testUI(t)
	isolateExtensions(t) // the built-in menu only (milestones register items)
	m := headerMenuModel()
	if m.NItems() != 1 {
		t.Fatalf("items = %d", m.NItems())
	}
	label := m.ItemAttributeValue(0, "label", nil)
	action := m.ItemAttributeValue(0, "action", nil)
	if label == nil || label.String() != menuLogout || action == nil || action.String() != actionLogout {
		t.Fatalf("item = %v → %v", label, action)
	}
}

// TestLogoutFlowGTK runs the real UI on the fake backend: a chat is open
// with a draft, Log out (app.logout, the header menu's action) unlinks, and
// afterwards nothing of the old account is on screen: no chats, no open
// chat, timeline, draft, history row or self avatar; the login page waits
// for a fresh QR.
func TestLogoutFlowGTK(t *testing.T) {
	testUI(t)
	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()

	app := gtk.NewApplication(AppID+".logout", gio.ApplicationNonUnique)
	exit := 0
	var failure string
	fail := func(msg string) {
		if failure == "" {
			failure = msg
		}
		app.Quit()
	}
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: "light", Width: 1000, Height: 700}, &exit)
		if err != nil {
			fail(err.Error())
			return
		}
		app.ConnectShutdown(u.shutdown)
		if u.sidebar.headerMenu == nil || u.sidebar.headerMenu.MenuModel() == nil {
			fail("header has no menu")
			return
		}
		if app.LookupAction("logout") == nil {
			fail("app.logout not installed")
			return
		}
		deadline := time.Now().Add(20 * time.Second)
		step := 0
		coreglib.TimeoutAdd(20, func() bool {
			if time.Now().After(deadline) {
				fail("timed out at step " + string(rune('0'+step)))
				return false
			}
			v := u.chatView
			switch step {
			case 0: // logged in, chats listed
				if !u.chatsLoaded || u.pages.VisibleChildName() != PageMain || u.sidebar.ids.NItems() == 0 {
					return true
				}
				u.sidebar.Select(fake.AliceChatID)
				step = 1
			case 1: // chat open: leave a draft, a history row, a search
				if !v.Loaded() || !gtk.BaseWidget(u.sidebar.self.Root).IsVisible() {
					return true
				}
				v.input.buf.SetText("draft of the old account")
				u.c.host().Ext("test.logout", func() any { return "old account" })
				v.SetHistoryProgress(40)
				// I7: Log out asks first; Cancel keeps everything.
				asked := 0
				u.askLogout = func(done func(bool)) { asked++; done(asked > 1) }
				u.app.ActivateAction("logout", nil)
				if asked != 1 || u.loggingOut.busy || u.logouts != 0 {
					fail("logged out without confirmation")
					return false
				}
				u.app.ActivateAction("logout", nil) // confirmed
				if asked != 2 || !u.loggingOut.busy {
					fail("confirmed logout did not start")
					return false
				}
				u.app.ActivateAction("logout", nil) // running: not asked again
				if asked != 2 {
					fail("asked again while logging out")
					return false
				}
				step = 2
			case 2: // EventLoggedOut handled
				if u.logouts == 0 {
					return true
				}
				switch {
				case u.pages.VisibleChildName() != PageLogin:
					fail("login page not shown")
				case v.ChatID() != "" || v.keys.NItems() != 0 || len(v.rows) != 0 || len(v.bound) != 0:
					fail("chat view kept the old chat")
				case v.input.text() != "" || len(v.drafts) != 0:
					fail("draft kept")
				case v.HistoryVisible() || v.name.Text() != "" || v.Subtitle() != "":
					fail("header/history row kept")
				case u.sidebar.ids.NItems() != 0 || u.sidebar.list.selected != "" || len(u.sidebar.list.chats) != 0:
					fail("chat list kept")
				case gtk.BaseWidget(u.sidebar.self.Root).IsVisible() || u.sidebar.selfJID != "":
					fail("self avatar kept")
				case u.content.VisibleChildName() != contentEmpty:
					fail("content pane not reset")
				case u.c.host().Ext("test.logout", nil) != nil:
					fail("extension state (Host.Ext) kept")
				default:
					step = 3
				}
			case 3: // the logout finished and a fresh QR arrived
				if u.loggingOut.busy || !u.logoutAction.Enabled() || u.login.stack.VisibleChildName() != qrPagePicture {
					return true
				}
				app.Quit()
				return false
			}
			return failure == ""
		})
	})
	if status := app.Run(nil); status != 0 || exit != 0 {
		t.Fatalf("app exit %d/%d", status, exit)
	}
	if failure != "" {
		t.Fatal(failure)
	}
}

// A profile answer for the previous account that lands after Reset is
// dropped; a fresh lookup shows the new one.
func TestSidebarResetDropsStaleSelf(t *testing.T) {
	testUI(t)
	s, q := newTestSidebar(t, newSidebarBackend()) // Self lookup in flight
	s.Reset()
	q.runOne(t)
	if s.selfJID != "" || gtk.BaseWidget(s.self.Root).IsVisible() {
		t.Fatal("stale profile applied after Reset")
	}
	s.loadSelf()
	q.runOne(t)
	if s.selfJID != "me@s.whatsapp.net" || !gtk.BaseWidget(s.self.Root).IsVisible() {
		t.Fatal("new profile not shown")
	}
}
