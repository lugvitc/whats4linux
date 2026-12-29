// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// I7: the confirmation offers Cancel (default, Escape) and Log out.
func TestLogoutDialogGTK(t *testing.T) {
	testUI(t)
	d := newLogoutDialog()
	if d.Message() != logoutConfirmTitle || d.Detail() != logoutConfirmDetail {
		t.Fatalf("texts %q / %q", d.Message(), d.Detail())
	}
	if b := d.Buttons(); !slices.Equal(b, []string{logoutConfirmCancel, logoutConfirmOK}) || b[logoutConfirmOKIdx] != logoutConfirmOK {
		t.Fatalf("buttons %v", b)
	}
	if d.CancelButton() != 0 || d.DefaultButton() != 0 || !d.Modal() {
		t.Fatalf("cancel %d default %d modal %v", d.CancelButton(), d.DefaultButton(), d.Modal())
	}
	// A message is shown literally, never as a printf format.
	if got := newAlertDialog("100% %s").Message(); got != "100% %s" {
		t.Fatalf("message %q", got)
	}
}

// L1, L3, L7 on the real UI over the fake backend: focus regained with a
// chat open withdraws its notification; a renamed chat and a new picture
// reach the open chat's header; chat toasts are dropped away from the main
// page and while logging out.
func TestSessionRulesGTK(t *testing.T) {
	testUI(t)
	fb, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	app := gtk.NewApplication(AppID+".session", gio.ApplicationNonUnique)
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
		if u.window.Title() != "Whats4Linux" || !hasLabel(u.content, "Whats4Linux") {
			fail("window and welcome pane must identify Whats4Linux")
			return
		}
		deadline := time.Now().Add(20 * time.Second)
		step := 0
		coreglib.TimeoutAdd(20, func() bool {
			if time.Now().After(deadline) {
				fail("timed out at step " + string(rune('0'+step)))
				return false
			}
			switch step {
			case 0:
				if !u.chatsLoaded || u.pages.VisibleChildName() != PageMain || u.sidebar.ids.NItems() == 0 {
					return true
				}
				u.sidebar.Select(fake.AliceChatID)
				step = 1
			case 1:
				if u.chatView.ChatID() != fake.AliceChatID {
					return true
				}
				// L1: unfocused, the open chat counts; focus withdraws.
				u.focusChanged(false)
				if !u.sidebar.list.unfocused {
					fail("unfocused not recorded")
				}
				u.notified = map[string]string{fake.AliceChatID: "m"}
				u.focusChanged(true)
				if _, ok := u.notified[fake.AliceChatID]; ok || u.sidebar.list.unfocused {
					fail("focus did not withdraw the open chat's notification")
				}
				// L3: a rename and a picture change reach the header.
				u.handle(model.Event{Type: model.EventChatUpdate, ChatID: fake.AliceChatID,
					Chat: &model.Chat{ID: fake.AliceChatID, Name: "Alice Renamed"}})
				if u.chatView.name.Text() != "Alice Renamed" || u.chatView.avatar.name != "Alice Renamed" {
					fail("header not renamed: " + u.chatView.name.Text())
				}
				u.handle(model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{ID: "other@s.whatsapp.net", Name: "X"}})
				u.chatView.chatChanged(nil)
				if u.chatView.name.Text() != "Alice Renamed" {
					fail("another chat renamed the header")
				}
				gen := u.chatView.avatar.gen
				u.handle(model.Event{Type: model.EventPictureUpdate, JID: fake.AliceChatID})
				u.handle(model.Event{Type: model.EventPictureUpdate, JID: "other@s.whatsapp.net"})
				if u.chatView.avatar.gen != gen+1 {
					fail("header avatar not reloaded exactly once")
				}
				// L7: chat toasts only on the main page, not while logging out.
				u.c.Toast("Message not sent")
				if !u.toastBox.RevealChild() || u.toastLabel.Text() != "Message not sent" {
					fail("chat toast not shown on the main page")
				}
				u.toastBox.SetRevealChild(false)
				u.loggingOut.busy = true
				u.c.Toast("Couldn't update the pin. Try again.")
				u.loggingOut.busy = false
				u.pages.SetVisibleChildName(PageLogin)
				u.c.Toast("Message not sent")
				if u.toastBox.RevealChild() {
					fail("chat toast shown during/after logout")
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
