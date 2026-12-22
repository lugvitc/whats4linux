package gtkui

// Desktop notifications. The backend decides which messages notify and
// publishes EventNotify; the UI shows each as a GNotification whose default
// action, app.open-chat, presents the window and opens the chat.

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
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
	// Learn the backend's markup handling off the main thread now, so the
	// first notification does not wait for D-Bus (notifyPrefMarkup).
	// g_set_application_name may only be called once per process.
	appNameOnce.Do(func() { glib.SetApplicationName(appName) })
	if !linuxDesktop {
		return false // let GIO select the platform backend
	}
	defer func() { go notifyPrefMarkup() }()
	be := notificationBackend(os.Getenv, fileExists, AppID)
	if be == "" {
		return false
	}
	if err := os.Setenv(envNotifyBackend, be); err != nil {
		log.Printf("notifications: %v", err)
		return false
	}
	notifyPrefForcedFdo.Store(be == notifyFallbackBackend)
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

// installNotificationActions registers app.open-chat and the native toast
// activation handler. Main thread.
func (u *ui) installNotificationActions(app *gtk.Application) {
	open := gio.NewSimpleAction(actionOpenChat, glib.NewVariantType("s"))
	open.ConnectActivate(func(p *glib.Variant) {
		if p == nil {
			return
		}
		u.openChatFromNotification(p.String())
	})
	app.AddAction(open)
	if notify.Available {
		// Toast activations arrive on a COM thread: post to the main loop.
		notify.SetActionHandler(func(a notify.Action) {
			u.poster.post(func() { u.notificationAction(a) })
		})
	}
}

// notificationAction runs a native toast activation on the main thread.
func (u *ui) notificationAction(a notify.Action) {
	switch a.Kind {
	case notify.Open:
		u.openChatFromNotification(a.ChatID)
	case notify.Reply:
		go func() {
			ctx := u.ctx
			if _, err := u.b.SendText(ctx, a.ChatID, a.Text); err != nil && ctx.Err() == nil {
				log.Printf("notification reply %s: %v", a.ChatID, err)
			}
		}()
	case notify.AcceptCall:
		if ctl := callCtlOf(u.c.host()); ctl != nil {
			ctl.fromNotification(callAnswer, a.CallID)
		}
	case notify.DeclineCall:
		if ctl := callCtlOf(u.c.host()); ctl != nil {
			ctl.fromNotification(callReject, a.CallID)
		}
	}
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
		notifyPrefMarkup() // the backend lookup (D-Bus) runs here, off the main thread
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
	if notify.Available {
		u.showNativeNotification(n, avatar)
		return
	}
	title, body := notifyPrefText(n.Title, n.Body, notifyPrefMarkup())
	gn := gio.NewNotification(title)
	gn.SetBody(body)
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

// notifyAppID is the Windows AppUserModelID of the app's toasts.
const notifyAppID = "Whats4Linux"

// notifyAppIcon is the app identity icon of Windows toasts: the executable
// carries it.
func notifyAppIcon() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

// showNativeNotification shows n as a native Windows toast: the chat avatar,
// the text, and Open/Reply actions. The toast is silent (the app plays its
// own sound). Main thread.
func (u *ui) showNativeNotification(n model.Notification, avatar string) {
	// Toast text is CDATA, not markup: no escaping.
	title, body := notifyPrefText(n.Title, n.Body, false)
	if err := notify.Show(notify.Options{
		AppID: notifyAppID, IconPath: notifyAppIcon(),
		Title: title, Body: body, AvatarPath: avatar,
		ChatID: n.ChatID, MessageID: n.MessageID, Actions: true,
	}); err != nil {
		log.Printf("notify: %v", err)
	}
	if u.notified == nil {
		u.notified = map[string]string{}
	}
	u.notified[n.ChatID] = n.MessageID
}

// Caps of notification text, in runes: a title is a name, a body one
// preview line (previewText's cap).
const (
	notifyPrefTitleMax = 64
	notifyPrefBodyMax  = 120
)

// notifyPrefText is the one choke point for the text of message,
// reaction, security and summary notifications (names, previews and
// counts all come from other people): invalid UTF-8 is replaced; control
// and format characters (bidi overrides, zero-width and tag characters)
// are removed except the emoji joiner (U+200D) and the tags of a
// subdivision flag (the emoji variation selector U+FE0F is not a format
// character and stays); line breaks and other whitespace runs become one
// space; the title is capped at notifyPrefTitleMax runes and the body at
// notifyPrefBodyMax (then "…"), never inside a grapheme cluster.
// With bodyMarkup the body's & < > are escaped: the freedesktop
// notification spec lets servers read the body as markup (GLib's
// freedesktop backend passes it unchanged), while the summary is plain
// text. Pure.
func notifyPrefText(title, body string, bodyMarkup bool) (string, string) {
	title, body = notifyPrefClean(title, notifyPrefTitleMax), notifyPrefClean(body, notifyPrefBodyMax)
	if bodyMarkup {
		body = notifyPrefEscaper.Replace(body)
	}
	return title, body
}

var notifyPrefEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// notifyPrefMaxTags caps the tag characters of one emoji tag sequence
// (the longest RGI subdivision flag has 6, including the cancel tag).
const notifyPrefMaxTags = 32

// notifyPrefClean is notifyPrefText for one string capped at max runes.
// Tag characters (U+E0020–E007F) are kept only inside an emoji tag
// sequence: right after the black flag U+1F3F4 or a kept tag, at most
// notifyPrefMaxTags of them (subdivision flags such as Scotland's). The
// cap never splits a grapheme cluster (notifyPrefCut).
func notifyPrefClean(s string, max int) string {
	out := make([]rune, 0, len(s))
	space := false
	tags := -1 // tags kept in the current tag sequence; -1 outside one
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		if notifyPrefIsTag(r) {
			if tags < 0 || tags >= notifyPrefMaxTags || space || (r == 0xE007F && tags == 0) {
				continue
			}
			out = append(out, r)
			tags++
			if r == 0xE007F { // cancel tag: the sequence ends
				tags = -1
			}
			continue
		}
		tags = -1
		switch {
		case unicode.IsSpace(r):
			space = len(out) > 0
			continue
		case r == 0x200D:
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			continue
		}
		if space {
			out = append(out, ' ')
			space = false
		}
		out = append(out, r)
		if r == 0x1F3F4 {
			tags = 0
		}
	}
	if len(out) > max {
		return strings.TrimRight(string(out[:notifyPrefCut(out, max)]), " ") + "…"
	}
	return string(out)
}

func notifyPrefIsTag(r rune) bool { return r >= 0xE0020 && r <= 0xE007F }

// notifyPrefCut is where to cut out to at most max runes without splitting
// a grapheme cluster: max, moved back to the start of the cluster it falls
// in (combining marks, ZWJ sequences, variation selectors, skin tones,
// keycaps, tag sequences, regional-indicator pairs, Hangul jamo). A
// single cluster longer than max is cut at max (better than nothing).
func notifyPrefCut(out []rune, max int) int {
	for cut := max; cut > 0; cut-- {
		if !notifyPrefExtends(out, cut) {
			return cut
		}
	}
	return max
}

// notifyPrefExtends reports whether out[i] continues the cluster of
// out[i-1] (an approximation of UAX #29's extended grapheme clusters for
// the cases names and previews contain). 0 < i < len(out).
func notifyPrefExtends(out []rune, i int) bool {
	r, prev := out[i], out[i-1]
	switch {
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc),
		r == 0x200D, prev == 0x200D,
		r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF,
		r >= 0x1F3FB && r <= 0x1F3FF,
		notifyPrefIsTag(r):
		return true
	case notifyPrefIsRI(r):
		n := 0 // regional indicators right before r
		for j := i - 1; j >= 0 && notifyPrefIsRI(out[j]); j-- {
			n++
		}
		return n%2 == 1
	case notifyPrefJamoVT(r):
		return notifyPrefHangul(prev)
	}
	return false
}

func notifyPrefIsRI(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// notifyPrefJamoVT: Hangul vowel and trailing-consonant jamo, which join
// the syllable before them.
func notifyPrefJamoVT(r rune) bool {
	return (r >= 0x1160 && r <= 0x11FF) || (r >= 0xD7B0 && r <= 0xD7FF)
}

func notifyPrefHangul(r rune) bool {
	return (r >= 0x1100 && r <= 0x11FF) || (r >= 0xAC00 && r <= 0xD7A3) || (r >= 0xD7B0 && r <= 0xD7FF)
}

// notifyPrefForcedFdo records that setupNotificationBackend forced GLib's
// freedesktop backend (the variable is unset again once read).
var notifyPrefForcedFdo atomic.Bool

// notifyPrefMarkup reports, once per process, whether notification
// bodies may be read as markup (notifyPrefBodyMarkup). The first call
// may query D-Bus: make it off the main thread.
var notifyPrefMarkup = sync.OnceValue(func() bool {
	return linuxDesktop && notifyPrefBodyMarkup(notifyPrefForcedFdo.Load(), os.Getenv, fileExists, notifyPrefGtkOwned)
})

// notifyPrefBodyMarkup reports whether GLib sends notifications through
// its freedesktop backend, whose servers may read the body as markup: the
// backend was forced (by us or GNOTIFICATION_BACKEND), or GLib picks it
// because the app is not sandboxed (the portal) and nothing owns
// org.gtk.Notifications (GNOME Shell, which shows bodies as plain text).
// When the owner cannot be asked, the body is escaped (safe side).
func notifyPrefBodyMarkup(forced bool, getenv func(string) string, exists func(string) bool, gtkOwned func() (bool, error)) bool {
	if forced {
		return true
	}
	if be := getenv(envNotifyBackend); be != "" {
		return be == notifyFallbackBackend
	}
	if exists(flatpakInfo) || getenv("SNAP") != "" {
		return false
	}
	owned, err := gtkOwned()
	return err != nil || !owned
}

// notifyPrefGtkOwned asks the session bus whether org.gtk.Notifications
// has an owner (≤ 500 ms). Blocking D-Bus I/O: off the main thread.
func notifyPrefGtkOwned() (bool, error) {
	ctx := context.Background()
	conn, err := gio.BusGetSync(ctx, gio.BusTypeSession)
	if err != nil {
		return false, err
	}
	args := glib.NewVariantTuple([]*glib.Variant{glib.NewVariantString("org.gtk.Notifications")})
	res, err := conn.CallSync(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
		"NameHasOwner", args, glib.NewVariantType("(b)"), gio.DBusCallFlagsNone, 500)
	if err != nil {
		return false, err
	}
	return res.ChildValue(0).Boolean(), nil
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
