package gtkui

// Desktop notifications. The backend decides which messages notify and
// publishes EventNotify; the UI shows each as a GNotification whose default
// action, app.open-chat, presents the window and opens the chat.

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	actionOpenChat = "open-chat" // app.open-chat(s chatID)
	notifyIDPrefix = "chat:"     // one notification per chat; a newer one replaces it
	notifyCategory = "im.received"

	// envNotifyBackend selects GLib's GNotification backend (a GIO
	// extension point): "freedesktop", "gtk", "portal".
	envNotifyBackend = "GNOTIFICATION_BACKEND"
	// notifyFallbackBackend talks org.freedesktop.Notifications directly;
	// every notification daemon (dunst, mako, GNOME Shell, Plasma) serves
	// it and it needs no installed .desktop file.
	notifyFallbackBackend = "freedesktop"
	flatpakInfo           = "/.flatpak-info"
)

// notificationID is the GNotification ID of a chat's notification.
func notificationID(chatID string) string { return notifyIDPrefix + chatID }

// desktopFileInstalled reports whether <appID>.desktop is in one of the XDG
// applications directories ($XDG_DATA_HOME, $XDG_DATA_DIRS, with the spec's
// defaults). Relative entries are ignored, as the spec requires.
func desktopFileInstalled(getenv func(string) string, exists func(string) bool, appID string) bool {
	home := getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(home) {
		home = ""
		if h := getenv("HOME"); filepath.IsAbs(h) {
			home = filepath.Join(h, ".local", "share")
		}
	}
	dirs := getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	for _, d := range append([]string{home}, filepath.SplitList(dirs)...) {
		if !filepath.IsAbs(d) {
			continue
		}
		if exists(filepath.Join(d, "applications", appID+".desktop")) {
			return true
		}
	}
	return false
}

// notificationBackend picks the GNotification backend to force, "" to keep
// GLib's choice. GLib prefers org.gtk.Notifications (GNOME Shell) and the
// portal, which both identify the app by its desktop ID: without an
// installed net.lugvitc.whats4linux.desktop GNOME Shell drops the
// notification. So when no such file is installed (a plain binary or
// `go run`), outside a sandbox (Flatpak or Snap, where GLib uses the
// portal, which knows the app), and the user did not choose a backend, the
// freedesktop backend is used.
func notificationBackend(getenv func(string) string, exists func(string) bool, appID string) string {
	if getenv(envNotifyBackend) != "" || exists(flatpakInfo) || getenv("SNAP") != "" {
		return ""
	}
	if desktopFileInstalled(getenv, exists, appID) {
		return ""
	}
	return notifyFallbackBackend
}

// fileExists reports whether path names an existing file.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// appName is the human-readable application name notification daemons
// show (GLib otherwise sends the binary's name).
const appName = "Whats4Linux"

var appNameOnce sync.Once

// setupNotificationBackend applies notificationBackend to the process
// environment and reports whether it set GNOTIFICATION_BACKEND (then
// scrubEnv unsets it again once GLib has created the backend). Call before
// the GApplication sends its first notification.
func setupNotificationBackend() bool {
	// g_set_application_name may only be called once per process.
	appNameOnce.Do(func() { glib.SetApplicationName(appName) })
	be := notificationBackend(os.Getenv, fileExists, AppID)
	if be == "" {
		return false
	}
	if err := os.Setenv(envNotifyBackend, be); err != nil {
		log.Printf("notifications: %v", err)
		return false
	}
	return true
}

// scrubEnv unsets Options.TransientEnv once the variables have been read:
// GTK reads GSK_RENDERER when it creates its first renderer (the window is
// realized by now) and GLib reads GNOTIFICATION_BACKEND when it creates the
// application's notification backend, which happens lazily, so it is
// created here first (withdrawing an ID never sent is a no-op). Programs
// the app launches (link handlers) then get the user's own environment.
// Main thread.
func (u *ui) scrubEnv() {
	if len(u.opts.TransientEnv) == 0 {
		return
	}
	if !u.window.Realized() {
		u.window.ConnectRealize(func() { u.scrubEnv() })
		return
	}
	for _, k := range u.opts.TransientEnv {
		if k == envNotifyBackend {
			u.app.WithdrawNotification(notifyIDPrefix) // instantiate the backend
		}
		if err := os.Unsetenv(k); err != nil {
			log.Printf("env: unset %s: %v", k, err)
		}
	}
	u.opts.TransientEnv = nil
}

// installNotificationActions registers app.open-chat. Main thread.
func (u *ui) installNotificationActions(app *gtk.Application) {
	open := gio.NewSimpleAction(actionOpenChat, glib.NewVariantType("s"))
	open.ConnectActivate(func(p *glib.Variant) {
		if p == nil {
			return
		}
		u.openChatFromNotification(p.String())
	})
	app.AddAction(open)
}

// openChatFromNotification presents the window (also from the tray) and
// opens the chat. Main thread.
func (u *ui) openChatFromNotification(chatID string) {
	u.window.SetVisible(true)
	u.window.Present()
	if chatID == "" || u.pages.VisibleChildName() != PageMain {
		return
	}
	u.sidebar.Select(chatID)
}

// notify announces n: the incoming sound when "Incoming sounds" is on
// (settings_sounds.go: throttled, silent in do-not-disturb), and a
// desktop notification with the chat's avatar as icon when "Message
// notifications" is on (the backend announces messages whatever that
// switch says, so the sound can play without banners). The avatar lookup
// runs off the main thread. Screenshot runs never notify.
func (u *ui) notify(n *model.Notification) {
	if n == nil || n.ChatID == "" || u.opts.Screenshot != "" {
		return
	}
	prefs := u.c.host().Prefs()
	if prefs.IncomingSounds {
		notifyPrefSound(u.c.host(), soundIncoming)
	}
	if !prefs.MessageNotifications {
		return
	}
	nn, epoch := *n, u.logouts
	go func() {
		avatar, err := u.b.AvatarPath(u.ctx, nn.ChatID)
		if err != nil {
			avatar = ""
		}
		u.poster.post(func() { u.sendNotification(nn, avatar, epoch) })
	}()
}

// sendNotification sends the GNotification, unless the app is quitting or
// the account logged out since the notification was prepared (epoch is
// u.logouts at EventNotify). Main thread.
func (u *ui) sendNotification(n model.Notification, avatar string, epoch int) {
	if u.ctx.Err() != nil || epoch != u.logouts {
		return
	}
	gn := gio.NewNotification(n.Title)
	gn.SetBody(n.Body)
	gn.SetCategory(notifyCategory)
	gn.SetDefaultActionAndTarget("app."+actionOpenChat, glib.NewVariantString(n.ChatID))
	if avatar != "" {
		gn.SetIcon(gio.NewFileIcon(gio.NewFileForPath(avatar)))
	}
	notifyPrefSend(u.app, notificationID(n.ChatID), gn)
	if u.notified == nil {
		u.notified = map[string]string{}
	}
	u.notified[n.ChatID] = n.MessageID
}

// notifyPrefSend sends a message notification (tests record it instead).
var notifyPrefSend = func(app *gtk.Application, id string, n *gio.Notification) { app.SendNotification(id, n) }

// notificationsToWithdraw lists the chats whose shown notification (shown:
// chat ID -> message ID) event ev makes stale: all of them on logout (the
// next account must not see them), the chat whose notified message was
// revoked, and a chat that was read (its unread count dropped to zero:
// here, once the open chat's receipts flush, or on another device). A
// message notifies only when unseen, and then it also counts as unread
// (one "seen" rule), so a zero count always means it was read. Pure.
func notificationsToWithdraw(shown map[string]string, ev model.Event) []string {
	if len(shown) == 0 {
		return nil
	}
	var out []string
	switch ev.Type {
	case model.EventLoggedOut:
		for chat := range shown {
			out = append(out, chat)
		}
		slices.Sort(out)
	case model.EventMessageDeleted:
		if msg, ok := shown[ev.ChatID]; ok && slices.Contains(ev.MessageIDs, msg) {
			out = append(out, ev.ChatID)
		}
	case model.EventChatUpdate:
		if c := ev.Chat; c != nil && c.Unread == 0 {
			if _, ok := shown[c.ID]; ok {
				out = append(out, c.ID)
			}
		}
	}
	return out
}

// withdrawStale withdraws the notifications ev makes stale. Main thread.
func (u *ui) withdrawStale(ev model.Event) {
	if len(u.notified) == 0 {
		return // the common case: nothing shown, nothing to look up
	}
	for _, chat := range notificationsToWithdraw(u.notified, ev) {
		u.withdrawNotification(chat)
	}
}

// withdrawNotification removes the chat's notification (once it is opened,
// read or revoked). Only chats this process notified are withdrawn
// (withdrawing creates GLib's notification backend). Main thread.
func (u *ui) withdrawNotification(chatID string) {
	if _, ok := u.notified[chatID]; !ok {
		return
	}
	delete(u.notified, chatID)
	u.app.WithdrawNotification(notificationID(chatID))
}

// withdrawAllNotifications clears what this process showed (on quit:
// their actions would have no window to open). Main thread.
func (u *ui) withdrawAllNotifications() {
	for chat := range u.notified {
		u.app.WithdrawNotification(notificationID(chat))
	}
	u.notified = nil
}
